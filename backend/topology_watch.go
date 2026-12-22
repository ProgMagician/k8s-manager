package main

// topology_watch.go —— 实时拓扑推送
// 机制：client-go SharedInformer 监听集群对象变更 → 去抖(1.5s) → 重建拓扑 → 通过 WebSocket 增量推送
// 前端不再需要点「刷新拓扑」，资源一变图就跟着变；WebSocket 断开时前端自动降级为轮询。
//
// 连接方式：GET /api/topology/watch?namespace=xxx&token=<JWT>
// （浏览器 WebSocket 无法自定义请求头，token 通过 query 传递）

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/tools/cache"
)

// topoWatchHub 订阅者集合
type topoWatchHub struct {
	mu      sync.RWMutex
	clients map[*topoWatchClient]struct{}
}

// topoWatchClient 单个前端连接
type topoWatchClient struct {
	conn *websocket.Conn
	ns   string
	send chan []byte
	once sync.Once
}

var (
	watchHubOnce sync.Once
	watchHubInst *topoWatchHub
)

// getWatchHub 获取全局 hub（懒初始化）
func getWatchHub() *topoWatchHub {
	watchHubOnce.Do(func() {
		watchHubInst = &topoWatchHub{clients: map[*topoWatchClient]struct{}{}}
	})
	return watchHubInst
}

func (h *topoWatchHub) add(c *topoWatchClient) {
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
}

func (h *topoWatchHub) remove(c *topoWatchClient) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
	c.once.Do(func() { c.conn.Close() })
}

// namespaces 返回当前订阅者涉及的所有命名空间（"" 表示全集群）
func (h *topoWatchHub) namespaces() []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	seen := map[string]bool{}
	out := []string{}
	for c := range h.clients {
		if !seen[c.ns] {
			seen[c.ns] = true
			out = append(out, c.ns)
		}
	}
	return out
}

// broadcast 重建各命名空间拓扑并推送给对应订阅者
func (h *topoWatchHub) broadcast(cl *K8sClients) {
	h.mu.RLock()
	if len(h.clients) == 0 {
		h.mu.RUnlock()
		return
	}
	// 按命名空间分组订阅者
	groups := map[string][]*topoWatchClient{}
	for c := range h.clients {
		groups[c.ns] = append(groups[c.ns], c)
	}
	h.mu.RUnlock()

	for ns, clients := range groups {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		topo, err := buildTopology(ctx, cl, ns)
		cancel()
		if err != nil {
			log.Printf("[topology-watch] 构建拓扑失败 ns=%s: %v", ns, err)
			continue
		}
		payload, err := json.Marshal(gin.H{"type": "topology", "data": topo})
		if err != nil {
			continue
		}
		for _, c := range clients {
			select {
			case c.send <- payload:
			default: // 客户端消费不过来，丢弃本次推送（下一轮会补上）
			}
		}
	}
}

// ---------------- HTTP / WebSocket 处理器 ----------------

var wsUpgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 4096,
	CheckOrigin:     func(r *http.Request) bool { return true }, // 内网平台，来源不限制
}

// topologyWatchHandler GET /api/topology/watch
func topologyWatchHandler(c *gin.Context) {
	if _, err := authFromRequest(c); err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}
	ns := c.Query("namespace")
	conn, err := wsUpgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		log.Printf("[topology-watch] WebSocket 升级失败: %v", err)
		return
	}
	client := &topoWatchClient{conn: conn, ns: ns, send: make(chan []byte, 4)}
	hub := getWatchHub()
	hub.add(client)
	log.Printf("[topology-watch] 客户端接入 ns=%q，当前订阅 %d 个", ns, len(hub.namespaces()))

	go client.writeLoop()
	go client.readLoop()

	// 首帧：立即推送一次当前拓扑
	cl, err := getClients()
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		topo, err := buildTopology(ctx, cl, ns)
		cancel()
		if err == nil {
			if payload, e := json.Marshal(gin.H{"type": "topology", "data": topo}); e == nil {
				select {
				case client.send <- payload:
				default:
				}
			}
		}
	}
}

// writeLoop 写消息 + 定时 ping 保活
func (c *topoWatchClient) writeLoop() {
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case msg, ok := <-c.send:
			if !ok {
				return
			}
			c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				getWatchHub().remove(c)
				return
			}
		case <-ticker.C:
			c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				getWatchHub().remove(c)
				return
			}
		}
	}
}

// readLoop 读取客户端消息（主要用于感知断开）
func (c *topoWatchClient) readLoop() {
	defer getWatchHub().remove(c)
	c.conn.SetReadLimit(4096)
	for {
		if _, _, err := c.conn.ReadMessage(); err != nil {
			return
		}
	}
}

// ---------------- Informer 监听 ----------------

// startTopologyWatcher 启动集群监听：任何相关对象变化都会触发一次拓扑重建与推送
func startTopologyWatcher(cl *K8sClients) {
	hub := getWatchHub()
	factory := informers.NewSharedInformerFactory(cl.Clientset, 10*time.Minute)

	var dirty atomic.Bool // 标记是否有变更
	mark := func(interface{}) { dirty.Store(true) }
	markAll := func(interface{}, interface{}) { dirty.Store(true) }
	del := func(interface{}) { dirty.Store(true) }
	handler := cache.ResourceEventHandlerFuncs{
		AddFunc:    mark,
		UpdateFunc: markAll,
		DeleteFunc: del,
	}

	factory.Core().V1().Pods().Informer().AddEventHandler(handler)
	factory.Core().V1().Nodes().Informer().AddEventHandler(handler)
	factory.Core().V1().Services().Informer().AddEventHandler(handler)
	factory.Core().V1().ConfigMaps().Informer().AddEventHandler(handler)
	factory.Core().V1().Secrets().Informer().AddEventHandler(handler)
	factory.Core().V1().PersistentVolumeClaims().Informer().AddEventHandler(handler)
	factory.Core().V1().Events().Informer().AddEventHandler(handler)
	factory.Storage().V1().StorageClasses().Informer().AddEventHandler(handler)
	factory.Apps().V1().Deployments().Informer().AddEventHandler(handler)
	factory.Apps().V1().StatefulSets().Informer().AddEventHandler(handler)
	factory.Apps().V1().DaemonSets().Informer().AddEventHandler(handler)
	factory.Networking().V1().Ingresses().Informer().AddEventHandler(handler)

	stop := make(chan struct{})
	factory.Start(stop)
	synced := factory.WaitForCacheSync(stop)
	log.Printf("[topology-watch] informer 已启动，缓存同步: %v", synced)

	// 去抖循环：变更后 1.5 秒重建一次，避免批量滚动更新时反复推送
	go func() {
		ticker := time.NewTicker(1500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if !dirty.Swap(false) {
					continue
				}
				hub.broadcast(cl)
			case <-stop:
				return
			}
		}
	}()
}

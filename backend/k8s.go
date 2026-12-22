package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	metricsv "k8s.io/metrics/pkg/client/clientset/versioned"
)

// K8sClients 封装各类 Kubernetes 客户端
type K8sClients struct {
	Config     *rest.Config
	Clientset  *kubernetes.Clientset
	Dynamic    dynamic.Interface
	Discovery  discovery.DiscoveryInterface
	Metrics    *metricsv.Clientset
	HasMetrics bool // metrics-server 是否可用
}

var (
	clientsOnce sync.Once
	clientsInst *K8sClients
	clientsErr  error
)

// getClients 单例初始化 K8s 客户端。优先用 KUBECONFIG 环境变量，
// 其次用程序目录下 config/kubeconfig，最后尝试 in-cluster（部署到集群内时）。
func getClients() (*K8sClients, error) {
	clientsOnce.Do(func() {
		clientsInst, clientsErr = buildClients()
	})
	return clientsInst, clientsErr
}

func buildClients() (*K8sClients, error) {
	var cfg *rest.Config
	var err error

	kubeConfig := os.Getenv("KUBECONFIG")
	if kubeConfig == "" {
		exe, _ := os.Executable()
		base := filepath.Dir(exe)
		candidates := []string{
			filepath.Join(base, "config", "kubeconfig"),
			filepath.Join(base, "kubeconfig"),
			"config/kubeconfig",
		}
		for _, c := range candidates {
			if _, e := os.Stat(c); e == nil {
				kubeConfig = c
				break
			}
		}
	}

	if kubeConfig != "" {
		cfg, err = clientcmd.BuildConfigFromFlags("", kubeConfig)
		if err != nil {
			return nil, fmt.Errorf("加载 kubeconfig 失败: %w", err)
		}
	} else if cfg, err = rest.InClusterConfig(); err != nil {
		return nil, fmt.Errorf("未找到 kubeconfig 且不在集群内: %w", err)
	}

	cfg.QPS = 100
	cfg.Burst = 200

	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("创建 clientset 失败: %w", err)
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("创建 dynamic client 失败: %w", err)
	}
	disc, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("创建 discovery client 失败: %w", err)
	}

	result := &K8sClients{
		Config:    cfg,
		Clientset: cs,
		Dynamic:   dyn,
		Discovery: disc,
	}

	// metrics-server 可能未安装，失败则降级（HasMetrics=false），不影响主功能
	mc, mErr := metricsv.NewForConfig(cfg)
	if mErr == nil {
		result.Metrics = mc
		ctx, cancel := context.WithTimeout(context.Background(), 5*1e9) // 5s
		defer cancel()
		_, mErr = mc.MetricsV1beta1().NodeMetricses().List(ctx, metav1.ListOptions{})
		result.HasMetrics = mErr == nil
	}
	return result, nil
}

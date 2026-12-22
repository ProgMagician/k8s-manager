package main

// 融合能力层轻量回归测试：只测纯函数与配置结构，不依赖集群。
import (
	"encoding/json"
	"os"
	"testing"
)

func TestFusionStatusLevel(t *testing.T) {
	cases := []struct {
		ok      bool
		partial bool
		want    string
	}{
		{true, false, "ready"},
		{false, true, "partial"},
		{false, false, "absent"},
	}
	for _, c := range cases {
		if got := statusLevel(c.ok, c.partial); got != c.want {
			t.Fatalf("statusLevel(%v,%v)=%s, want %s", c.ok, c.partial, got, c.want)
		}
	}
}

func TestFusionHasCloudReady(t *testing.T) {
	nodes := []fusionNode{
		{Name: "k8s-master01", Status: "Ready"},
		{Name: "k8s-cloud01", Status: "NotReady"},
	}
	if hasCloudReady(nodes) {
		t.Fatal("cloud node NotReady should not be treated as ready")
	}
	nodes[1].Status = "Ready"
	if !hasCloudReady(nodes) {
		t.Fatal("cloud node Ready should be detected")
	}
}

func TestFusionConfigFile(t *testing.T) {
	data, err := os.ReadFile("config/fusion-config.json")
	if err != nil {
		t.Fatalf("read fusion config: %v", err)
	}
	var cfg fusionConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("parse fusion config: %v", err)
	}
	if len(cfg.Layers) < 6 {
		t.Fatalf("expected 6 DR layers, got %d", len(cfg.Layers))
	}
	if len(cfg.Sites) < 2 || len(cfg.DataServices) < 5 || len(cfg.Tenants) < 5 {
		t.Fatalf("fusion config incomplete: sites=%d data=%d tenants=%d", len(cfg.Sites), len(cfg.DataServices), len(cfg.Tenants))
	}
}

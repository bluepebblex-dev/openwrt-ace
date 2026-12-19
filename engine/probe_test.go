package main

import (
	"reflect"
	"testing"
)

func TestProbeURLsDefault(t *testing.T) {
	t.Setenv("ACE_PROBE_URLS", "")
	got := probeURLs()
	if len(got) != 1 || got[0] != defaultProbeURL {
		t.Fatalf("未设置时应回退历史默认基准, got %v", got)
	}
	if plain := probePlainURL(); plain != defaultPlainProbeURL {
		t.Fatalf("未设置时明文基准应保持历史值, got %q", plain)
	}
}

func TestProbeURLsCustom(t *testing.T) {
	t.Setenv("ACE_PROBE_URLS", " https://a.example/ping , , http://b.example/generate_204 , not-a-url, ftp://c.example/x ")
	got := probeURLs()
	want := []string{"https://a.example/ping", "http://b.example/generate_204"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("自定义基准解析错误: got %v, want %v", got, want)
	}
}

func TestProbeURLsAllInvalidFallsBack(t *testing.T) {
	t.Setenv("ACE_PROBE_URLS", "garbage, ftp://x.example/y")
	got := probeURLs()
	if len(got) != 1 || got[0] != defaultProbeURL {
		t.Fatalf("全非法时应回退历史默认基准, got %v", got)
	}
}

func TestProbePlainURLPrefersHTTP(t *testing.T) {
	t.Setenv("ACE_PROBE_URLS", "https://a.example/ping, http://b.example/pong")
	if got := probePlainURL(); got != "http://b.example/pong" {
		t.Fatalf("应优先取 http:// 项, got %q", got)
	}
}

func TestProbePlainURLDowngradesHTTPS(t *testing.T) {
	t.Setenv("ACE_PROBE_URLS", "https://a.example:443/ping")
	if got := probePlainURL(); got != "http://a.example/ping" {
		t.Fatalf("全 https 时应降级为明文并去掉 443, got %q", got)
	}
}

func TestProbeUnderlayTarget(t *testing.T) {
	// 默认：和改造前硬编码的 www.gstatic.com:80 + /generate_204 完全一致。
	t.Setenv("ACE_PROBE_URLS", "")
	addr, path, err := probeUnderlayTarget()
	if err != nil {
		t.Fatal(err)
	}
	if addr != "www.gstatic.com:80" || path != "/generate_204" {
		t.Fatalf("默认 underlay 目标变了: addr=%q path=%q", addr, path)
	}

	// 自定义：域名原样保留(交给出口侧解析)，端口缺省 80，带 query。
	t.Setenv("ACE_PROBE_URLS", "http://probe.example/custom?x=1")
	addr, path, err = probeUnderlayTarget()
	if err != nil {
		t.Fatal(err)
	}
	if addr != "probe.example:80" || path != "/custom?x=1" {
		t.Fatalf("自定义 underlay 目标解析错误: addr=%q path=%q", addr, path)
	}
}

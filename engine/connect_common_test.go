package main

import (
	"reflect"
	"testing"

	"github.com/bluepebblex-dev/openwrt-ace/engine/internal/core"
)

// 端口默认值：三套 connect 路径原先各有一份相同的六行赋值。抽出来后
// 必须保证：0 填默认、非 0 原样保留、mixed/api 两个端口互不干扰。
func TestApplyDefaultPorts(t *testing.T) {
	cases := []struct {
		name       string
		mixed, api int
		wantMixed  int
		wantAPI    int
	}{
		{"both zero", 0, 0, core.DefaultMixedPort, core.DefaultAPIPort},
		{"mixed set", 19000, 0, 19000, core.DefaultAPIPort},
		{"api set", 0, 19001, core.DefaultMixedPort, 19001},
		{"both set", 19000, 19001, 19000, 19001},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			opts := options{mixedPort: c.mixed, apiPort: c.api}
			applyDefaultPorts(&opts)
			if opts.mixedPort != c.wantMixed || opts.apiPort != c.wantAPI {
				t.Fatalf("got (%d, %d), want (%d, %d)", opts.mixedPort, opts.apiPort, c.wantMixed, c.wantAPI)
			}
		})
	}
}

func eps(endpoints ...string) []cachedEndpoint {
	out := make([]cachedEndpoint, 0, len(endpoints))
	for _, e := range endpoints {
		out = append(out, cachedEndpoint{Endpoint: e, Working: true})
	}
	return out
}

// 候选端点筛选：和改造前的内联逻辑逐字等价——
// -pick 固定一个（找不到报错）、否则按 cached 顺序取全部 Working 且非空的
// 端点、截断到 connectMaxAttempts。
func TestSelectCandidateEndpointsWorking(t *testing.T) {
	results := []cachedEndpoint{
		{Endpoint: "a", Working: true},
		{Endpoint: "b", Working: false}, // 失活跳过
		{Endpoint: "", Working: true},   // 空地址跳过
		{Endpoint: "c", Working: true},
	}
	got, err := selectCandidateEndpoints(results, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []cachedEndpoint{results[0], results[3]}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestSelectCandidateEndpointsCap(t *testing.T) {
	// 生成 connectMaxAttempts+2 个可用端点，验证只取前 connectMaxAttempts 个。
	results := make([]cachedEndpoint, 0, connectMaxAttempts+2)
	for i := 0; i < connectMaxAttempts+2; i++ {
		results = append(results, cachedEndpoint{Endpoint: string(rune('a' + i)), Working: true})
	}
	got, err := selectCandidateEndpoints(results, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != connectMaxAttempts {
		t.Fatalf("got %d candidates, want cap %d", len(got), connectMaxAttempts)
	}
	if got[0].Endpoint != "a" || got[len(got)-1].Endpoint != string(rune('a'+connectMaxAttempts-1)) {
		t.Fatalf("cap 应该保留 cached 顺序的前 N 个, got %v", got)
	}
}

func TestSelectCandidateEndpointsPick(t *testing.T) {
	results := eps("a", "b", "c")

	got, err := selectCandidateEndpoints(results, "b")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Endpoint != "b" {
		t.Fatalf("-pick 应固定一个端点, got %v", got)
	}

	// 找一个不在缓存里的 pick：必须报错，不能静默回退到全部端点——
	// 静默回退会让用户以为连的是指定节点，实际连了别的。
	if _, err := selectCandidateEndpoints(results, "z"); err == nil {
		t.Fatal("未知 -pick 应报错")
	}
}

func TestSelectCandidateEndpointsEmpty(t *testing.T) {
	got, err := selectCandidateEndpoints(nil, "")
	if err != nil || len(got) != 0 {
		t.Fatalf("空结果应交给调用方处理重扫, got %v err=%v", got, err)
	}
	got, err = selectCandidateEndpoints([]cachedEndpoint{{Endpoint: "x", Working: false}}, "")
	if err != nil || len(got) != 0 {
		t.Fatalf("全部失活应返回空结果, got %v err=%v", got, err)
	}
}

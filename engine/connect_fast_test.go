package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"net"
	"testing"
	"time"
)

func withTestMasqueAccount(t *testing.T) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate EC key: %v", err)
	}
	privDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatalf("marshal EC key: %v", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatalf("marshal public key: %v", err)
	}
	saved := masqueAcct
	masqueAcct = &masqueAccount{
		PrivateKey: base64.StdEncoding.EncodeToString(privDER),
		PeerPublicKey: "-----BEGIN PUBLIC KEY-----\n" +
			base64.StdEncoding.EncodeToString(pubDER) +
			"\n-----END PUBLIC KEY-----\n",
		IPv4: "172.16.0.2",
	}
	t.Cleanup(func() { masqueAcct = saved })
}

func TestFastSeedEndpointRefusesEmpty(t *testing.T) {
	start := time.Now()
	if _, ok := fastSeedEndpoint(context.Background(), nil, 200*time.Millisecond); ok {
		t.Fatal("empty seeds must not succeed")
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("empty seeds took %v", d)
	}
}

func TestFastSeedListLeadsWithUpstreamDefault(t *testing.T) {
	if len(fastConnectSeeds) == 0 {
		t.Fatal("fast seed list is empty")
	}
	if fastConnectSeeds[0] != "162.159.198.2:443" {
		t.Fatalf("first fast seed = %q, want upstream default 162.159.198.2:443", fastConnectSeeds[0])
	}
	for _, ep := range fastConnectSeeds {
		host, port, err := net.SplitHostPort(ep)
		if err != nil || net.ParseIP(host) == nil || port == "" {
			t.Fatalf("fast seed %q is not a valid ip:port", ep)
		}
	}
}

func TestFastSeedEndpointHonoursBudget(t *testing.T) {
	withTestMasqueAccount(t)
	// A loopback port that refuses (or silently drops) must neither count as a
	// handshake nor hold the connect path past the fast-path budget.
	start := time.Now()
	if _, ok := fastSeedEndpoint(context.Background(), []string{"127.0.0.1:1"}, 300*time.Millisecond); ok {
		t.Fatal("loopback discard must not count as a handshake")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("fast seed exceeded budget: %v", d)
	}
}

// spike-warpregion: 命令行验证 WARP 出口地区机制（helper -> 核验 loc -> QUIC 迁移 -> 断 helper 复验）。
// 纯 spike 工具，不属于 ace 引擎正式命令；不碰 UI、不写状态文件、不改路由。
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"time"

	connectip "github.com/Diniboy1123/connect-ip-go"
	"github.com/Diniboy1123/usque/api"
	"github.com/amnezia-vpn/amneziawg-go/tun/netstack"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
	"github.com/yosida95/uritemplate/v3"
)

const (
	connectURI = "https://cloudflareaccess.com"
	sni        = "consumer-masque.cloudflareclient.com"
	regURL     = "https://api.cloudflareclient.com/v0a4471/reg"
	userAgent  = "WARP for Android"
	clientVer  = "a-6.35-4471"
)

type account struct {
	ID         string `json:"id"`
	Token      string `json:"token"`
	PrivateKey string `json:"private_key"`
	PeerPubKey string `json:"peer_public_key"`
	IPv4       string `json:"ipv4"`
	IPv6       string `json:"ipv6"`
	Masque     masque `json:"masque"`
}
type masque struct {
	ID         string `json:"id"`
	Token      string `json:"token"`
	PrivateKey string `json:"private_key"`
	PeerPubKey string `json:"peer_public_key"`
	IPv4       string `json:"ipv4"`
	IPv6       string `json:"ipv6"`
}

type regResp struct {
	ID     string `json:"id"`
	Token  string `json:"token"`
	Config struct {
		Peers []struct {
			PublicKey string `json:"public_key"`
		} `json:"peers"`
		Interface struct {
			Addresses struct {
				V4 string `json:"v4"`
				V6 string `json:"v6"`
			} `json:"addresses"`
		} `json:"interface"`
	} `json:"config"`
}

var verbose bool

func dbg(format string, args ...any) {
	if verbose {
		fmt.Fprintf(os.Stderr, "[dbg] "+format+"\n", args...)
	}
}

func doJSON(ctx context.Context, client *http.Client, method, url, bearer, ua, ver string, body any) ([]byte, error) {
	var r io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = strings.NewReader(string(raw))
	}
	req, err := http.NewRequestWithContext(ctx, method, url, r)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", ua)
	req.Header.Set("CF-Client-Version", ver)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(raw))
	}
	return raw, nil
}

func randomB64(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buf), nil
}

// 与引擎 masque.go 相同的两步注册；-register 时才调用。
func registerDevice(ctx context.Context, client *http.Client) (*masque, error) {
	placeholder, _ := randomB64(32)
	serial, _ := randomB64(8)
	raw, err := doJSON(ctx, client, http.MethodPost, regURL, "", userAgent, clientVer, map[string]any{
		"key": placeholder, "install_id": "", "fcm_token": "",
		"tos":   time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		"model": "PC", "serial_number": serial, "os_version": "10",
		"key_type": "curve25519", "tunnel_type": "wireguard", "locale": "en_US",
	})
	if err != nil {
		return nil, err
	}
	var first regResp
	if err := json.Unmarshal(raw, &first); err != nil {
		return nil, err
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	privDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return nil, err
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return nil, err
	}
	raw, err = doJSON(ctx, client, http.MethodPatch, regURL+"/"+first.ID, first.Token, userAgent, clientVer, map[string]any{
		"key":      base64.StdEncoding.EncodeToString(pubDER),
		"key_type": "secp256r1", "tunnel_type": "masque", "name": "spike",
	})
	if err != nil {
		return nil, err
	}
	var second regResp
	if err := json.Unmarshal(raw, &second); err != nil {
		return nil, err
	}
	if len(second.Config.Peers) == 0 {
		return nil, fmt.Errorf("no peer in enrol response")
	}
	return &masque{ID: first.ID, Token: first.Token, PrivateKey: base64.StdEncoding.EncodeToString(privDER),
		PeerPubKey: second.Config.Peers[0].PublicKey, IPv4: second.Config.Interface.Addresses.V4, IPv6: second.Config.Interface.Addresses.V6}, nil
}

func (m masque) tlsConfig() (*tls.Config, error) {
	privDER, err := base64.StdEncoding.DecodeString(m.PrivateKey)
	if err != nil {
		return nil, err
	}
	priv, err := x509.ParseECPrivateKey(privDER)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode([]byte(m.PeerPubKey))
	if block == nil {
		return nil, fmt.Errorf("peer public key not PEM")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	peerPub, ok := parsed.(*ecdsa.PublicKey)
	if !ok {
		return nil, fmt.Errorf("peer public key not ECDSA")
	}
	certDER, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
		SerialNumber: big.NewInt(0), NotBefore: time.Now(), NotAfter: time.Now().Add(24 * time.Hour),
	}, &x509.Certificate{}, &priv.PublicKey, priv)
	if err != nil {
		return nil, err
	}
	return api.PrepareTlsConfig(priv, peerPub, [][]byte{certDER}, sni, false)
}

// endpoint: host:port (IP literal)。默认用已知 MASQUE 池地址。
func resolveEndpoint(ctx context.Context, endpoint string) (*net.UDPAddr, error) {
	host, portStr, err := net.SplitHostPort(endpoint)
	if err != nil {
		return nil, err
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		addrs, err2 := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err2 != nil || len(addrs) == 0 {
			return nil, fmt.Errorf("resolve %s: %v", host, err2)
		}
		addr = addrs[0]
	}
	var port int
	if _, err := fmt.Sscanf(portStr, "%d", &port); err != nil {
		return nil, err
	}
	return &net.UDPAddr{IP: net.IP(addr.AsSlice()), Port: port}, nil
}

// dialH3 复制 usque api.connectTunnelHTTP3，但额外返回 *quic.Conn 供迁移使用。
func dialH3(ctx context.Context, tlsCfg *tls.Config, endpoint *net.UDPAddr, dialer net.Dialer) (*net.UDPConn, *quic.Transport, *quic.Conn, *http3.Transport, *connectip.Conn, error) {
	var udpConn *net.UDPConn
	var err error
	if endpoint.IP.To4() == nil {
		udpConn, err = net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv6zero, Port: 0})
	} else {
		udpConn, err = net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	}
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	qtr := &quic.Transport{Conn: udpConn, ConnectionIDLength: 20}
	conn, err := qtr.Dial(ctx, endpoint, tlsCfg, &quic.Config{
		EnableDatagrams: true, KeepAlivePeriod: 20 * time.Second,
		HandshakeIdleTimeout: 8 * time.Second, MaxIdleTimeout: 60 * time.Second,
	})
	if err != nil {
		udpConn.Close()
		return nil, nil, nil, nil, nil, err

	}
	tr := &http3.Transport{
		EnableDatagrams:    true,
		AdditionalSettings: map[uint64]uint64{0x276: 1},
		DisableCompression: true,
	}
	hconn := tr.NewClientConn(conn)
	template := uritemplate.MustNew(connectURI)
	ipConn, rsp, err := connectip.Dial(ctx, hconn, template, "cf-connect-ip", http.Header{"User-Agent": []string{""}}, true)
	if err != nil {
		tr.Close()
		conn.CloseWithError(0, "connect-ip dial failed")
		udpConn.Close()
		return nil, nil, nil, nil, nil, err
	}
	dbg("connect-ip dial response: %s", rsp.Status)
	return udpConn, qtr, conn, tr, ipConn, nil
}

type spikeTunnel struct {
	tnet   *netstack.Net
	conn   *connectip.Conn
	qconn  *quic.Conn
	client *http.Client
}

func newSpikeTunnel(local []netip.Addr, mtu int, qconn *quic.Conn, ipConn *connectip.Conn) (*spikeTunnel, error) {
	dev, tnet, err := netstack.CreateNetTUN(local, []netip.Addr{netip.MustParseAddr("1.1.1.1")}, mtu)
	if err != nil {
		return nil, err
	}
	tr := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return tnet.DialContext(ctx, "tcp", "www.cloudflare.com:443")
		},
	}
	st := &spikeTunnel{tnet: tnet, conn: ipConn, qconn: qconn, client: &http.Client{Transport: tr}}
	go func() {
		buf := make([]byte, mtu+128)
		bufs := [][]byte{buf}
		sizes := []int{0}
		for {
			if _, err := dev.Read(bufs, sizes, 0); err != nil {
				return
			}
			if _, err := ipConn.WritePacket(buf[:sizes[0]]); err != nil {
				return
			}
		}
	}()
	ctx, stopPump := context.WithCancel(context.Background())
	_ = stopPump
	go func() {
		buf := make([]byte, mtu+128)
		for ctx.Err() == nil {
			n, err := ipConn.ReadPacket(buf, true)
			if err != nil {
				return
			}
			if _, err := dev.Write([][]byte{buf[:n]}, 0); err != nil {
				return
			}
		}
	}()
	return st, nil
}

// trace 返回 Cloudflare 观测到的 loc/ip/colo。
func (st *spikeTunnel) trace(ctx context.Context) (map[string]string, error) {
	resp, err := st.client.Get("https://www.cloudflare.com/cdn-cgi/trace") // URL host 被 DialContext 忽略
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			out[k] = v
		}
	}
	return out, nil
}

func main() {
	accountPath := flag.String("account", "", "account json path (default: ./ace-account.json)")
	endpoint := flag.String("endpoint", "162.159.198.2:443", "MASQUE H3 endpoint")
	phase := flag.String("phase", "dial", "dial | migrate")
	register := flag.Bool("register", false, "register a fresh MASQUE device and print it")
	verbose = *verboseFlag()
	flag.Parse()
	_ = phase

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 20 * time.Second}
	if *register {
		m, err := registerDevice(ctx, client)
		if err != nil {
			log.Fatalf("register: %v", err)
		}
		raw, _ := json.MarshalIndent(m, "", "  ")
		fmt.Println(string(raw))
		return
	}
	path := *accountPath
	if path == "" {
		path = "ace-account.json"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		log.Fatalf("read account: %v", err)
	}
	var a account
	if err := json.Unmarshal(data, &a); err != nil {
		log.Fatalf("parse account: %v", err)
	}
	m := a.Masque
	if m.PrivateKey == "" {
		log.Fatalf("account %s has no masque device (use -register)", path)
	}
	tlsCfg, err := m.tlsConfig()
	if err != nil {
		log.Fatalf("tls config: %v", err)
	}
	ep, err := resolveEndpoint(ctx, *endpoint)
	if err != nil {
		log.Fatalf("endpoint: %v", err)
	}
	udpConn, qtr, qconn, tr, ipConn, err := dialH3(ctx, tlsCfg, ep, net.Dialer{})
	if err != nil {
		log.Fatalf("dial h3: %v", err)
	}
	defer func() { ipConn.Close(); tr.Close(); qconn.CloseWithError(0, "done"); qtr.Close(); udpConn.Close() }()
	fmt.Printf("CONNECTED endpoint=%s local_v4=%s local_v6=%s\n", ep, m.IPv4, m.IPv6)
	fmt.Printf("QUIC state: version=%d\n", qconn.ConnectionState().Version)

	var local []netip.Addr
	for _, s := range []string{m.IPv4, m.IPv6} {
		if a, err := netip.ParseAddr(s); err == nil {
			local = append(local, a)
		}
	}
	st, err := newSpikeTunnel(local, 1280, qconn, ipConn)
	if err != nil {
		log.Fatalf("netstack: %v", err)
	}
	res, err := st.trace(ctx)
	if err != nil {
		log.Fatalf("trace: %v", err)
	}
	fmt.Printf("TRACE loc=%s ip=%s colo=%s\n", res["loc"], res["ip"], res["colo"])
	if *phase == "migrate" {
		// 新 path 绑定本机默认网卡（当前网络），模拟「helper 断开后回到本机」。
		directConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
		if err != nil {
			log.Fatalf("direct udp: %v", err)
		}
		directTr := &quic.Transport{Conn: directConn, ConnectionIDLength: 20}
		path, err := qconn.AddPath(directTr)
		if err != nil {
			log.Fatalf("AddPath: %v", err)
		}
		t0 := time.Now()
		probeCtx, probeCancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer probeCancel()
		if err := path.Probe(probeCtx); err != nil {
			log.Fatalf("Probe: %v", err)
		}
		fmt.Printf("MIGRATE probe ok in %s\n", time.Since(t0))
		if err := path.Switch(); err != nil {
			log.Fatalf("Switch: %v", err)
		}
		fmt.Println("MIGRATE switch ok")
		// 给旧 path 一点收尾时间，然后复验。
		time.Sleep(500 * time.Millisecond)
		res2, err := st.trace(ctx)
		if err != nil {
			log.Fatalf("trace after migrate: %v", err)
		}
		fmt.Printf("TRACE_AFTER loc=%s ip=%s colo=%s\n", res2["loc"], res2["ip"], res2["colo"])
	}
}

func verboseFlag() *bool {
	return flag.Bool("v", false, "verbose")
}

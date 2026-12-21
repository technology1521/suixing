package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"codexmobile/internal/endpoint"
	"codexmobile/internal/link"
	"codexmobile/internal/rpc"
)

func TestDirectChoices(t *testing.T) {
	const active = net.FlagUp | net.FlagRunning | net.FlagBroadcast
	interfaces := []net.Interface{
		{Name: "vEthernet (WSL)", Flags: active},
		{Name: "vmnet8", Flags: active},
		{Name: "Hyper-V", Flags: active},
		{Name: "OpenVPN", Flags: active},
		{Name: "Wi-Fi Direct", Flags: active},
		{Name: "br-2e9cfd01", Flags: active},
		{Name: "tun0", Flags: active},
		{Name: "wlan0", Flags: net.FlagUp | net.FlagBroadcast},
		{Name: "ppp0", Flags: active | net.FlagPointToPoint},
		{Name: "lo", Flags: active | net.FlagLoopback},
	}
	addrs := func(i *net.Interface) ([]net.Addr, error) {
		var addresses []string
		switch i.Name {
		case "eth0":
			addresses = []string{"172.27.0.2"}
		case "以太网":
			addresses = []string{"192.168.5.20", "10.0.0.2"}
		case "WLAN":
			addresses = []string{"172.27.0.10", "10.0.0.2", "127.0.0.1", "169.254.1.2", "203.0.113.17", "fd00::1"}
		case "enp1s0":
			return nil, errors.New("adapter disappeared")
		case "wlp3s0":
			addresses = []string{"192.168.3.10"}
		default:
			t.Fatalf("unexpected adapter %q", i.Name)
		}
		var result []net.Addr
		for _, address := range addresses {
			result = append(result, &net.IPNet{IP: net.ParseIP(address)})
		}
		return result, nil
	}
	if got := lanChoices(interfaces, addrs); len(got) != 0 {
		t.Fatalf("selected unavailable or virtual adapters %v", got)
	}
	interfaces = append(interfaces,
		net.Interface{Name: "eth0", Flags: active, HardwareAddr: net.HardwareAddr{0x00, 0x15, 0x5d, 1, 2, 3}},
		net.Interface{Name: "以太网", Flags: active},
		net.Interface{Name: "enp1s0", Flags: active},
		net.Interface{Name: "WLAN", Flags: active},
		net.Interface{Name: "wlp3s0", Flags: active},
	)
	want := []string{"172.27.0.10:18859", "10.0.0.2:18859", "192.168.3.10:18859", "192.168.5.20:18859", "172.27.0.2:18859"}
	if got := lanChoices(interfaces, addrs); !slices.Equal(got, want) {
		t.Fatalf("unexpected direct addresses %v, want %v", got, want)
	}
}

func TestDirectSelection(t *testing.T) {
	defaultPort, _ := directAddress("https://10.34.0.1:443")
	customPort, _ := directAddress("https://10.34.0.1:18859")
	if !directHost(defaultPort, "10.34.0.1") || !directHost(defaultPort, "10.34.0.1:443") ||
		directHost(defaultPort, "10.34.0.2") || directHost(customPort, "10.34.0.1") || directHost(customPort, "10.34.0.1:443") {
		t.Fatal("direct HTTPS Host did not match the selected interface and port")
	}
	for _, input := range []string{"localhost:18859", "0.0.0.0:18859", "[::]:18859", "[::ffff:192.168.0.22]:18859", "8.8.8.8:443", "172.32.0.1:1234", "100.64.0.1:8000", "10.0.0.1:0", "10.0.0.1", "10.0.0.1:65536", "10.0.0.1:18859?x=2"} {
		if _, err := directSite(input); err == nil {
			t.Errorf("allowed %q", input)
		}
	}
	for _, input := range []string{"192.168.1.23:18859", "10.34.0.1:443", "172.31.255.1:10443", "127.0.0.1:8081"} {
		if site, err := directSite(input); err != nil || site != "https://"+input {
			t.Errorf("failed %q", input)
		}
	}
	ctx := context.Background()
	args := options{direct: "127.0.0.1:18859"}
	s, err := prepare(ctx, args, nil, console{})
	if err != nil || !s.Direct || s.Server != "https://127.0.0.1:18859" || len(s.Projects) != 0 {
		t.Fatal("first direct start")
	}
	for _, o := range []options{{server: s.Server}, {direct: args.direct, server: s.Server}, {direct: "10.2.0.1:18859"}} {
		if _, err := prepare(ctx, o, s, console{}); err == nil {
			t.Fatal("unsafe endpoint change")
		}
	}
	for _, o := range []options{{}, {direct: "auto"}, args} {
		restored, err := prepare(ctx, o, s, console{})
		if err != nil || !restored.Direct || restored.Server != s.Server || restored.ID != s.ID {
			t.Fatal("cannot restore endpoint")
		}
	}
	args.reset = true
	fresh, err := prepare(ctx, args, s, console{})
	if err != nil || fresh.ID == s.ID || fresh.Secret == s.Secret || fresh.Owner != 0 {
		t.Fatal("reset reused a pairing")
	}
}

func TestDirectPinnedCertificate(t *testing.T) {
	s := testState()
	s.Direct = true
	s.Server = "https://192.168.0.15:18859"
	addr, err := directAddress(s.Server)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.tlsIdentity(addr.Addr()); err == nil {
		t.Fatal("paired client generated a new certificate")
	}
	s.Owner = 0
	cert, err := s.tlsIdentity(addr.Addr())
	if err != nil {
		t.Fatal(err)
	}
	s.Owner = 1234
	path := filepath.Join(t.TempDir(), "direct.state")
	if err = saveState(path, s); err != nil {
		t.Fatal(err)
	}
	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" && bytes.Contains(stored, []byte(base64.StdEncoding.EncodeToString(s.PrivateKey))) {
		t.Fatal("unprotected Windows key")
	}
	info, err := os.Stat(path)
	if err != nil || runtime.GOOS == "linux" && info.Mode().Perm() != 0600 {
		t.Fatal("unexpected state permissions")
	}
	again, err := loadState(path)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := again.tlsIdentity(addr.Addr())
	if err != nil || !bytes.Equal(cert.Leaf.Raw, restored.Leaf.Raw) {
		t.Fatal("certificate changed")
	}
	if _, err = again.tlsIdentity(addr.Addr().Next()); err == nil {
		t.Fatal("accepted wrong IP")
	}
	again.PrivateKey[0] ^= 1
	if _, err = again.tlsIdentity(addr.Addr()); err == nil {
		t.Fatal("accepted malformed key")
	}
}

type phoneClient struct {
	site, secret string
	client       *http.Client
}

func (c phoneClient) api(t *testing.T, method string, body link.Frame, dst any) {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, c.site+"/mobile/api/"+method, bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", c.site)
	req.Header.Set("Authorization", "Bearer "+c.secret)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("%s returned %d", method, res.StatusCode)
	}
	if err = json.NewDecoder(res.Body).Decode(dst); err != nil {
		t.Fatal(err)
	}
}

func TestDirectPhoneLifecycle(t *testing.T) {
	probe, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := probe.Addr().String()
	probe.Close()
	path := filepath.Join(t.TempDir(), "direct.state")
	s, err := prepare(context.Background(), options{direct: addr}, nil, console{})
	if err != nil {
		t.Fatal(err)
	}
	phone := phoneClient{site: s.Server, secret: "sx2_" + link.Random(32)}
	var pinned string
	for round := 0; round < 2; round++ {
		func() {
			ctx, stop := context.WithTimeout(context.Background(), 6*time.Second)
			defer stop()
			local, err := startDirect(path, s)
			if err != nil {
				t.Fatal(err)
			}
			defer local.close()
			hash := fmt.Sprintf("%x", sha256.Sum256(s.Certificate))
			if round == 0 {
				pinned = hash
				leaf, err := x509.ParseCertificate(s.Certificate)
				if err != nil {
					t.Fatal(err)
				}
				roots := x509.NewCertPool()
				roots.AddCert(leaf)
				phone.client = &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}}
			} else if pinned != hash {
				t.Fatal("certificate changed after restart")
			}
			defer phone.client.CloseIdleConnections()
			res, err := phone.client.Get(phone.site + socketPath)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode != 404 {
				t.Fatalf("phone received socket response %d", res.StatusCode)
			}
			in, keyboard := io.Pipe()
			defer in.Close()
			defer keyboard.Close()
			out, screen := io.Pipe()
			defer out.Close()
			defer screen.Close()
			a := agent{state: s, path: path, local: local.socket, console: console{bufio.NewScanner(in), screen}, slots: make(chan struct{}, 8),
				handle: func(ctx context.Context, r rpc.Request) rpc.Response { return rpc.Response{} }}
			finished := make(chan error, 1)
			go func() { finished <- local.run(ctx, &a); screen.Close() }()
			scanner := bufio.NewScanner(out)
			if round == 0 {
				var uri string
				for scanner.Scan() {
					if strings.HasPrefix(scanner.Text(), phone.site+"#") {
						uri = scanner.Text()
						break
					}
				}
				prefix := phone.site + "#sha256=" + pinned + "&code="
				code, ok := strings.CutPrefix(uri, prefix)
				if !ok || !link.Code.MatchString(code) {
					t.Fatal("bad pairing URI")
				}
				key, err := ecdh.P256().GenerateKey(rand.Reader)
				if err != nil {
					t.Fatal(err)
				}
				var claim link.Frame
				phone.api(t, "claim", link.Frame{Code: code, Public: base64.StdEncoding.EncodeToString(key.PublicKey().Bytes())}, &claim)
				_, check, err := endpoint.Derive(key, claim.Public, claim.ID, claim.Owner)
				if err != nil {
					t.Fatal(err)
				}
				go func() { fmt.Fprintln(keyboard, check) }()
			}
			online := false
			for scanner.Scan() {
				if strings.Contains(scanner.Text(), "已连接") {
					online = true
					break
				}
			}
			if !online {
				t.Fatal("pairing failed")
			}
			var devices []struct {
				ID     string
				Online bool
			}
			phone.api(t, "devices", link.Frame{}, &devices)
			if len(devices) != 1 || !devices[0].Online || devices[0].ID != s.ID {
				t.Fatal("wrong device after pairing")
			}
			if round == 0 {
				stop()
			} else {
				phone.api(t, "forget", link.Frame{ID: s.ID}, &struct{}{})
			}
			select {
			case err := <-finished:
				if round == 0 && err != nil || round == 1 && !errors.Is(err, errRevoked) {
					t.Fatalf("end %d: %v", round, err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("did not disconnect")
			}
		}()
		s, err = loadState(path)
		if err != nil || s == nil {
			t.Fatal("state missing")
		}
	}
}

package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"codexmobile/internal/relay"
)

var (
	errDirect      = errors.New("请指定电脑的内网 IPv4 和端口，例如 -direct 192.168.1.23:18859")
	errBind        = errors.New("无法打开局域网地址，请检查本机 IP 和端口占用。已配对设备更换地址时请用 -reset 重新配对")
	errCertificate = errors.New("本机直连证书无效或已过期，请用 -reset 重新配对")
)

const localPort = 18859

// A phone needs a LAN-facing interface. Do not infer that from the subnet:
// a real access point and a WSL adapter can both use 172.27.x.x. Explicit
// -direct IP:port remains available for custom bridges and private networks.
func lanPriority(iface net.Interface) int {
	const active = net.FlagUp | net.FlagRunning | net.FlagBroadcast
	if iface.Flags&active != active || iface.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
		return 0
	}
	name := strings.ToLower(strings.TrimSpace(iface.Name))
	for _, prefix := range []string{"docker", "br-", "veth", "virbr", "vbox", "vmnet", "tun", "tap", "utun", "wg", "zt", "cni", "flannel", "wintun", "本地连接*", "local area connection*"} {
		if strings.HasPrefix(name, prefix) {
			return 0
		}
	}
	for _, marker := range []string{"wsl", "hyper-v", "hyperv", "virtual", "vmware", "vpn", "tunnel", "wireguard", "tailscale", "zerotier", "wi-fi direct", "虚拟", "隧道"} {
		if strings.Contains(name, marker) {
			return 0
		}
	}
	// In a Linux guest even a virtual adapter may simply be named "eth0".
	// A bridged guest can still be reachable, so keep it as a last choice.
	if hw := iface.HardwareAddr; len(hw) >= 3 {
		switch [3]byte(hw) {
		case [3]byte{0x00, 0x15, 0x5d}, [3]byte{0x00, 0x0c, 0x29}, [3]byte{0x00, 0x50, 0x56}, [3]byte{0x08, 0x00, 0x27}, [3]byte{0x52, 0x54, 0x00}:
			return 1
		}
	}
	switch {
	case strings.HasPrefix(name, "wl"), strings.Contains(name, "wi-fi"), strings.Contains(name, "wifi"), strings.Contains(name, "无线"):
		return 4
	case strings.HasPrefix(name, "en"), strings.HasPrefix(name, "eth"), strings.HasPrefix(name, "以太网"):
		return 3
	default:
		return 2
	}
}

func directChoices() []string {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	return lanChoices(interfaces, (*net.Interface).Addrs)
}

func lanChoices(interfaces []net.Interface, addrs func(*net.Interface) ([]net.Addr, error)) []string {
	// Retain OS order within each group, including each adapter's primary IP.
	slices.SortStableFunc(interfaces, func(a, b net.Interface) int {
		return lanPriority(b) - lanPriority(a)
	})
	var choices []string
	seen := make(map[netip.Addr]bool)
	for _, iface := range interfaces {
		if lanPriority(iface) == 0 {
			continue
		}
		addresses, err := addrs(&iface)
		if err != nil {
			continue
		}
		for _, raw := range addresses {
			ipNet, ok := raw.(*net.IPNet)
			if !ok {
				continue
			}
			address, ok := netip.AddrFromSlice(ipNet.IP)
			ip := address.Unmap()
			if !ok || !ip.Is4() || !ip.IsPrivate() || seen[ip] {
				continue
			}
			seen[ip] = true
			choices = append(choices, netip.AddrPortFrom(ip, localPort).String())
		}
	}
	return choices
}

func directAddress(site string) (netip.AddrPort, error) {
	addr, err := netip.ParseAddrPort(strings.TrimPrefix(site, "https://"))
	ip := addr.Addr()
	if err != nil || !ip.Is4() || (!ip.IsPrivate() && !ip.IsLoopback()) || addr.Port() == 0 || site != "https://"+addr.String() {
		return netip.AddrPort{}, errDirect
	}
	return addr, nil
}

func directSite(input string) (string, error) {
	if input == "auto" {
		choices := directChoices()
		if len(choices) == 0 {
			return "", errors.New("未找到可用的局域网 IPv4。请连接 Wi-Fi 或网线，或改用中继")
		}
		input = choices[0]
	}
	site := "https://" + input
	if _, err := directAddress(site); err != nil {
		return "", err
	}
	return site, nil
}

func (s *state) connectionString(code string) string {
	if !s.Direct {
		return s.Server + "#code=" + code
	}
	return fmt.Sprintf("%s#sha256=%x&code=%s", s.Server, sha256.Sum256(s.Certificate), code)
}

// Keep the DER certificate and private key in the same user-protected state
// file as the pairing keys. An existing phone pins the entire certificate.
func (s *state) tlsIdentity(ip netip.Addr) (tls.Certificate, error) {
	if s.Owner == 0 && len(s.Certificate) == 0 {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return tls.Certificate{}, errCertificate
		}
		serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
		if err != nil {
			return tls.Certificate{}, errCertificate
		}
		serial.Add(serial, big.NewInt(1))
		now := time.Now()
		cert := &x509.Certificate{
			SerialNumber: serial, Subject: pkix.Name{CommonName: "Suixing"},
			NotBefore: now.Add(-24 * time.Hour), NotAfter: now.AddDate(5, 0, 0),
			KeyUsage:              x509.KeyUsageDigitalSignature,
			ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			IPAddresses:           []net.IP{net.IP(ip.AsSlice())},
			BasicConstraintsValid: true,
		}
		s.Certificate, err = x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
		if err != nil {
			return tls.Certificate{}, errCertificate
		}
		s.PrivateKey, err = x509.MarshalECPrivateKey(key)
		if err != nil {
			return tls.Certificate{}, errCertificate
		}
	}
	key, err := x509.ParseECPrivateKey(s.PrivateKey)
	if err != nil {
		return tls.Certificate{}, errCertificate
	}
	leaf, err := x509.ParseCertificate(s.Certificate)
	if err != nil || !key.PublicKey.Equal(leaf.PublicKey) || leaf.VerifyHostname(ip.String()) != nil ||
		time.Now().After(leaf.NotAfter) || time.Now().Before(leaf.NotBefore) ||
		leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) != nil {
		return tls.Certificate{}, errCertificate
	}
	return tls.Certificate{Certificate: [][]byte{s.Certificate}, PrivateKey: key, Leaf: leaf}, nil
}

type directService struct {
	socket          string
	phone, computer *http.Server
	failed          chan error
}

func localServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 50 * time.Second,
		IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10,
		ErrorLog: log.New(io.Discard, "", 0),
	}
}

const socketPath = "/mobile/api/connect"

// HTTPS clients may omit the default port in Host, even for an explicit :443.
func directHost(address netip.AddrPort, host string) bool {
	return host == address.String() || address.Port() == 443 && host == address.Addr().String()
}

func startDirect(path string, s *state) (*directService, error) {
	address, err := directAddress(s.Server)
	if err != nil {
		return nil, err
	}
	cert, err := s.tlsIdentity(address.Addr())
	if err != nil {
		return nil, err
	}
	h, err := relay.New(relay.Options{Site: s.Server, Store: path + ".devices.json", LocalID: s.ID})
	if err != nil {
		return nil, errors.New("无法读取本机配对设备表，请检查配对文件和目录权限")
	}
	phone, err := net.Listen("tcp4", address.String())
	if err != nil {
		return nil, errBind
	}
	local, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		phone.Close()
		return nil, errBind
	}
	d := &directService{socket: "http://" + local.Addr().String(), failed: make(chan error, 2)}
	d.phone = localServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		source, err := netip.ParseAddrPort(r.RemoteAddr)
		ip := source.Addr().Unmap()
		if err != nil || !ip.IsPrivate() && !ip.IsLoopback() || !directHost(address, r.Host) || r.URL.Path == socketPath || r.Header.Get("Upgrade") != "" {
			http.NotFound(w, r)
			return
		}
		h.ServeHTTP(w, r)
	}))
	d.phone.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}
	d.computer = localServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != socketPath || r.Host != local.Addr().String() || r.Header.Get("Origin") != "" {
			http.NotFound(w, r)
			return
		}
		r.Host = address.String()
		h.ServeHTTP(w, r)
	}))
	go func() { d.failed <- d.phone.ServeTLS(phone, "", "") }()
	go func() { d.failed <- d.computer.Serve(local) }()
	return d, nil
}

func (d *directService) run(parent context.Context, a *agent) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.run(ctx) }()
	select {
	case err := <-done:
		return err
	case <-d.failed:
		cancel()
		<-done
		return errors.New("局域网服务已中断，请检查网络后重新启动")
	}
}

func (d *directService) close() {
	// The revocation notification can reach the companion before the phone
	// receives its final HTTP response. Let that request flush before exit.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := d.phone.Shutdown(ctx); err != nil {
		d.phone.Close()
	}
	d.computer.Close()
}

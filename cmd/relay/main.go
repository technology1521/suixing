// Command relay starts the independent Suixing routing and distribution service.
package main

import (
	"codexmobile/internal/relay"
	"flag"
	"log"
	"net"
	"net/http"
	"time"
)

func main() {
	var opts relay.Options
	listen := flag.String("listen", "127.0.0.1:18858", "本机监听地址")
	flag.StringVar(&opts.Site, "site", "", "独立通信服务的 HTTPS 地址，不带路径和尾斜线")
	flag.StringVar(&opts.Store, "store", "state/devices.json", "设备记录位置")
	flag.StringVar(&opts.Web, "web", "web", "下载页目录")
	flag.StringVar(&opts.Downloads, "downloads", "downloads", "安装包目录")
	flag.BoolVar(&opts.ProxyIP, "proxy-ip", false, "使用本机反向代理写入的 X-Real-IP 做配对限流")
	flag.Parse()
	host, _, err := net.SplitHostPort(*listen)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		log.Fatal("请监听回环地址，通过独立的 HTTPS 反向代理提供服务")
	}
	handler, err := relay.New(opts)
	if err != nil {
		log.Fatal(err)
	}
	srv := http.Server{Addr: *listen, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 12 * time.Second, WriteTimeout: 65 * time.Second, IdleTimeout: 75 * time.Second, MaxHeaderBytes: 16384}
	log.Printf("随行服务启动于 %s/mobile/", *listen)
	log.Fatal(srv.ListenAndServe())
}

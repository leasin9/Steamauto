package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Steamauto/Steamauto-go/internal/auth"
	"github.com/Steamauto/Steamauto-go/internal/config"
	"github.com/Steamauto/Steamauto-go/internal/logger"
	"github.com/Steamauto/Steamauto-go/internal/notify"
	"github.com/Steamauto/Steamauto-go/internal/steam"
	"github.com/Steamauto/Steamauto-go/internal/store"
	"github.com/Steamauto/Steamauto-go/internal/tlsutil"
	"github.com/Steamauto/Steamauto-go/internal/uu"
	"github.com/Steamauto/Steamauto-go/internal/web"
	"github.com/Steamauto/Steamauto-go/internal/worker"
)

const version = "2.0.0-go"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "auth-link" {
		runAuthLinkCLI(os.Args[2:])
		return
	}

	var (
		listenAddr = flag.String("listen", envOr("STEAMAUTO_LISTEN", ":8443"), "HTTPS 监听地址，例如 :8443")
		publicIP   = flag.String("public-ip", envOr("STEAMAUTO_PUBLIC_IP", ""), "公网 IP（留空则自动检测）")
		dataDir    = flag.String("data-dir", envOr("STEAMAUTO_DATA_DIR", "data"), "数据与配置存储目录")
		tlsCert    = flag.String("tls-cert", envOr("STEAMAUTO_TLS_CERT", ""), "自定义 HTTPS 证书路径（可选）")
		tlsKey     = flag.String("tls-key", envOr("STEAMAUTO_TLS_KEY", ""), "自定义 HTTPS 私钥路径（可选）")
		showVer    = flag.Bool("version", false, "显示版本信息")
	)
	// Accept old service unit arguments during upgrades. IPs no longer grant access.
	flag.Bool("trust-proxy", false, "已弃用，设备授权不使用 IP 地址")
	flag.Parse()

	if *showVer {
		fmt.Printf("Steamauto %s\n", version)
		return
	}

	absDataDir, err := filepath.Abs(*dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "无法解析数据目录: %v\n", err)
		os.Exit(1)
	}
	_ = os.MkdirAll(absDataDir, 0o700)

	log := logger.Default()
	log.Configure(filepath.Join(absDataDir, "logs"), "info")
	defer log.Close()

	cfgStore, err := config.NewStore(filepath.Join(absDataDir, "config.json"))
	if err != nil {
		log.Error("Main", "加载配置失败: %v", err)
		os.Exit(1)
	}
	log.SetLevel(cfgStore.Get().LogLevel)

	ip := strings.TrimSpace(*publicIP)
	if ip == "" {
		ip = tlsutil.DetectPublicIP()
	}

	cert, certPath, _, err := tlsutil.EnsureCertificate(filepath.Join(absDataDir, "certs"), *tlsCert, *tlsKey, ip)
	if err != nil {
		log.Error("Main", "初始化 HTTPS 证书失败: %v", err)
		os.Exit(1)
	}
	log.Info("TLS", "HTTPS 证书就绪: %s (公网 IP: %s)", certPath, ip)

	authMgr, err := auth.Open(filepath.Join(absDataDir, "devices.json"))
	if err != nil {
		log.Error("Main", "加载设备授权失败: %v", err)
		os.Exit(1)
	}

	monitorStore, err := store.NewMonitorStore(filepath.Join(absDataDir, "monitor.json"))
	if err != nil {
		log.Error("Main", "初始化监控数据存储失败: %v", err)
		os.Exit(1)
	}

	notifier := notify.New(cfgStore, log)
	steamClient := steam.NewClient(filepath.Join(absDataDir, "sessions"), log)
	uuClient := uu.NewClient(log)
	workerMgr := worker.NewManager(cfgStore, log, notifier, steamClient, uuClient, monitorStore)

	baseURL := buildBaseURL(ip, *listenAddr)
	adminSock := filepath.Join(absDataDir, "admin.sock")

	srv := web.NewServer(web.ServerOptions{
		ListenAddr: *listenAddr,
		BaseURL:    baseURL,
		AdminSock:  adminSock,
		TLSCert:    cert,
		CertFile:   *tlsCert, KeyFile: *tlsKey,
		AuthMgr:  authMgr,
		CfgStore: cfgStore,
		Log:      log,
		Notifier: notifier,
		Steam:    steamClient,
		UU:       uuClient,
		Monitor:  monitorStore,
		Workers:  workerMgr,
	})

	if err := srv.Start(); err != nil {
		log.Error("Main", "启动 Web 控制台失败: %v", err)
		os.Exit(1)
	}

	fmt.Printf("Steamauto %s 已启动，HTTPS 控制台地址: %s/\n", version, baseURL)
	fmt.Printf("在服务器上手动生成设备授权链接: ./steamauto auth-link --data-dir %q\n", absDataDir)

	go workerMgr.AutoLoginOnStartup()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	sig := <-sigCh
	log.Info("Main", "收到信号 %v，正在优雅退出...", sig)

	workerMgr.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

func runAuthLinkCLI(args []string) {
	fs := flag.NewFlagSet("auth-link", flag.ExitOnError)
	dataDir := fs.String("data-dir", envOr("STEAMAUTO_DATA_DIR", "data"), "数据目录")
	note := fs.String("note", "", "设备备注，例如 手机")
	ttlMin := fs.Int("ttl", 15, "授权链接有效时间（分钟）")
	_ = fs.Parse(args)

	sock := filepath.Join(*dataDir, "admin.sock")
	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return net.DialTimeout("unix", sock, 3*time.Second)
			},
		},
	}

	q := url.Values{}
	q.Set("note", *note)
	q.Set("ttl", strconv.Itoa(*ttlMin))
	resp, err := client.PostForm("http://unix/auth-link", q)
	if err != nil {
		fmt.Fprintf(os.Stderr, "无法连接到运行中的 Steamauto 服务 (%s): %v\n", sock, err)
		os.Exit(1)
	}
	defer resp.Body.Close()

	var out struct {
		URL       string `json:"url"`
		ExpiresAt string `json:"expires_at"`
		Error     string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		fmt.Fprintf(os.Stderr, "解析响应失败: %v\n", err)
		os.Exit(1)
	}
	if resp.StatusCode != http.StatusOK || out.URL == "" || out.Error != "" {
		fmt.Fprintf(os.Stderr, "生成授权链接失败: %s\n", out.Error)
		os.Exit(1)
	}
	fmt.Printf("授权链接 (单次使用，有效期至 %s):\n%s\n", out.ExpiresAt, out.URL)
}

func buildBaseURL(ip, listenAddr string) string {
	_, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		port = "8443"
	}
	host := ip
	if strings.Contains(ip, ":") {
		host = "[" + ip + "]"
	}
	if port == "443" {
		return "https://" + host
	}
	return "https://" + host + ":" + port
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

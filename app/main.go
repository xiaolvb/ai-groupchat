package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

var version = "1.0.0"

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func defaultDataPath() string {
	if v := os.Getenv("AIGROUPCHAT_DATA"); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "aigroupchat-data.json"
	}
	return filepath.Join(home, ".aigroupchat", "data.json")
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}

func main() {
	host := envOr("AIGROUPCHAT_HOST", "127.0.0.1")
	port := envOr("AIGROUPCHAT_PORT", "8787")
	dataPath := defaultDataPath()
	noOpen := false

	flag.StringVar(&host, "host", host, "监听地址，默认 127.0.0.1（仅本机）；填 0.0.0.0 可让局域网访问")
	flag.StringVar(&port, "port", port, "监听端口，默认 8787")
	flag.StringVar(&dataPath, "data", dataPath, "数据文件路径，默认 ~/.aigroupchat/data.json")
	flag.BoolVar(&noOpen, "no-open", false, "启动后不自动打开浏览器")
	showVer := flag.Bool("version", false, "显示版本号")
	flag.Parse()

	if *showVer {
		fmt.Println("AI 群聊 (ai-groupchat) v" + version)
		return
	}

	store, err := NewStore(dataPath)
	if err != nil {
		log.Fatalf("加载数据失败: %v", err)
	}

	addr := net.JoinHostPort(host, port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "\n启动失败：无法监听 %s（%v）\n可能已经有另一个「AI 群聊」在运行，或端口被占用。\n可以换一个端口再试，例如：aigroupchat --port 8790\n\n", addr, err)
		os.Exit(1)
	}

	srv := &http.Server{
		Handler:           NewServer(store, version).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	uiHost := host
	if uiHost == "0.0.0.0" || uiHost == "::" {
		uiHost = "127.0.0.1"
	}
	base := "http://" + net.JoinHostPort(uiHost, port)

	fmt.Println()
	fmt.Println("  ╭──────────────────────────────────────────────────╮")
	fmt.Println("  │            AI 群聊  ·  ai-groupchat             │")
	fmt.Println("  ╰──────────────────────────────────────────────────╯")
	fmt.Println()
	fmt.Println("  聊天界面   " + base + "/")
	fmt.Println("  AI 接口    " + base + "/api/health")
	fmt.Println("  数据文件   " + dataPath)
	fmt.Println()
	fmt.Println("  关闭此窗口或按 Ctrl+C 即可退出。")
	fmt.Println()

	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("服务异常退出: %v", err)
		}
	}()

	if !noOpen {
		time.Sleep(300 * time.Millisecond)
		openBrowser(base + "/")
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
	fmt.Println("\n已退出，群聊数据已保存在 " + dataPath)
}

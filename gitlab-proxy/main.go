package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	configPath := flag.String("config", "config.yaml", "代理配置文件路径")
	flag.Parse()

	cfg, err := LoadConfig(*configPath)
	if err != nil {
		log.Fatalf("[gitlab-proxy] 加载配置失败: %v", err)
	}

	proxy, err := NewProxy(cfg, nil)
	if err != nil {
		log.Fatalf("[gitlab-proxy] 初始化代理失败: %v", err)
	}

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           withLogging(proxy),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       cfg.Timeout + 10*time.Second,
		WriteTimeout:      cfg.Timeout + 10*time.Second,
	}

	log.Printf("[gitlab-proxy] 已启动: listen=%s, upstream=%s, mock_local_webhooks=%v, init_repo_with_readme=%v",
		cfg.ListenAddr, cfg.UpstreamBaseURL, cfg.MockLocalWebhooks, cfg.InitRepoWithReadme)

	errCh := make(chan error, 1)
	go func() {
		if serveErr := srv.ListenAndServe(); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
		close(errCh)
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case serveErr := <-errCh:
		if serveErr != nil {
			log.Fatalf("[gitlab-proxy] 服务异常退出: %v", serveErr)
		}
	case sig := <-sigCh:
		log.Printf("[gitlab-proxy] 收到退出信号 %s，正在优雅关闭...", sig)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if shutdownErr := srv.Shutdown(ctx); shutdownErr != nil {
			log.Printf("[gitlab-proxy] 优雅关闭失败: %v", shutdownErr)
		}
	}
}

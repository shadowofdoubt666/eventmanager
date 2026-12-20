package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/shadowofdoubt666/eventmanager/internal/api"
	"github.com/shadowofdoubt666/eventmanager/internal/auth"
	"github.com/shadowofdoubt666/eventmanager/internal/config"
	"github.com/shadowofdoubt666/eventmanager/internal/db"
	"github.com/shadowofdoubt666/eventmanager/internal/push"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "vapid-keygen":
			runVAPIDKeygen()
			return
		case "healthcheck":
			runHealthcheck()
			return
		case "backup":
			if len(os.Args) < 3 {
				fmt.Fprintln(os.Stderr, "usage: eventmanager backup <destination.db>")
				os.Exit(2)
			}
			runBackup(os.Args[2])
			return
		case "serve":
			// continue to server
		default:
			fmt.Fprintf(os.Stderr, "unknown command: %s\n", os.Args[1])
			os.Exit(2)
		}
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg, err := config.Load()
	if err != nil {
		logger.Error("config load failed", "err", err)
		os.Exit(1)
	}

	store, err := db.Open(cfg.DBPath, cfg.DBMaxSizeMB)
	if err != nil {
		logger.Error("database open failed", "err", err)
		os.Exit(1)
	}
	defer store.Close()

	var oidcClient *auth.GoogleOIDC
	if cfg.IsGoogleConfigured() {
		oidcClient = auth.NewGoogleOIDC(cfg.GoogleClientID, cfg.GoogleSecret, cfg.GoogleRedirectURI(), cfg.SessionSecret)
	} else {
		logger.Warn("Google OAuth credentials not set; sign-in disabled until GOOGLE_CLIENT_ID and GOOGLE_CLIENT_SECRET are configured")
	}

	var pushSender push.Sender
	if cfg.IsVAPIDConfigured() {
		pushSender = push.NewVAPIDSender(cfg.VAPIDPublicKey, cfg.VAPIDPrivateKey, cfg.VAPIDSubject)
	} else {
		logger.Warn("VAPID keys not set; Web Push reminders disabled")
	}

	pushSvc := push.NewService(store, pushSender, cfg.BasePath, logger)
	srvHandler := api.NewServer(cfg, store, oidcClient, pushSvc, logger)

	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srvHandler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go pushSvc.RunWorker(ctx)
	go runSessionCleaner(ctx, store, logger)

	go func() {
		logger.Info("eventmanager listening",
			"addr", cfg.ListenAddr,
			"base_path", cfg.BasePath,
			"google_oauth", cfg.IsGoogleConfigured(),
			"web_push", cfg.IsVAPIDConfigured(),
			"allow_registration", cfg.AllowRegistration,
		)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server error", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down gracefully")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdownCtx)
}

func runSessionCleaner(ctx context.Context, store *db.Store, logger *slog.Logger) {
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := store.PruneExpiredSessions(ctx); err != nil {
				logger.Warn("session prune failed", "err", err)
			}
		}
	}
}

func runVAPIDKeygen() {
	pub, priv, err := push.GenerateVAPIDKeys()
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to generate VAPID keys: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("VAPID_PUBLIC_KEY=%s\nVAPID_PRIVATE_KEY=%s\n", pub, priv)
}

func runHealthcheck() {
	addr := strings.TrimSpace(os.Getenv("APP_LISTEN_ADDR"))
	if addr == "" {
		addr = ":8080"
	}
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + addr + "/healthz")
	if err != nil {
		os.Exit(1)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		os.Exit(1)
	}
}

func runBackup(dstPath string) {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(1)
	}
	store, err := db.Open(cfg.DBPath, cfg.DBMaxSizeMB)
	if err != nil {
		fmt.Fprintf(os.Stderr, "db open error: %v\n", err)
		os.Exit(1)
	}
	defer store.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := store.Backup(ctx, dstPath); err != nil {
		fmt.Fprintf(os.Stderr, "backup failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("backup written to %s\n", dstPath)
}

package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8000"
	}
	host := os.Getenv("HOST")
	addr := host + ":" + port
	if host == "" {
		addr = ":" + port
	}

	// Lifespan equivalents: seed built-in rooms (routes/rooms.py import-time
	// ensure_builtin_rooms()) and start the periodic data archive.
	EnsureBuiltinRooms()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go StartArchiveLoop(ctx)

	// Voice media server (static/voice.json; absent or enabled:false = off).
	if voiceCfg, present, err := loadVoiceConfig(); err != nil {
		fmt.Fprintf(os.Stderr, "voice config error: %v (voice disabled)\n", err)
	} else if present && voiceCfg.Enabled {
		keys, err := loadOrCreateVoiceKeys()
		if err != nil {
			fmt.Fprintln(os.Stderr, "voice keys error:", err)
		} else {
			voiceKeys = keys
		}
		srv, err := startVoiceServer(voiceCfg)
		if err != nil {
			fmt.Fprintln(os.Stderr, "voice server error:", err)
			os.Exit(1)
		}
		voiceSrv = srv
		defer voiceSrv.Close()
		fmt.Printf("voice server listening on %s (%s, cluster %s)\n", voiceSrv.addr, voiceCfg.ServerName, voiceCfg.Cluster)
	}

	router := NewRouter()
	registerAll(router)

	srv := &http.Server{
		Addr:              addr,
		Handler:           router,
		ReadHeaderTimeout: 30 * time.Second,
	}
	go func() {
		fmt.Printf("recrun listening on %s\n", addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fmt.Fprintln(os.Stderr, "server error:", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}

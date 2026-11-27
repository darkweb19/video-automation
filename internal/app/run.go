package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Run starts the video automation service and handles its command-line modes.
func Run() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	mode, recoveryUsername, validCommand := parseRuntimeCommand(os.Args[1:])
	if !validCommand {
		fmt.Fprintln(os.Stderr, "usage: video-automation [storage-path|invite-code|recovery-code [username]]")
		os.Exit(2)
	}
	storage, err := resolveRuntimeStorage(os.Getenv, os.ReadFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "storage initialization refused:", err)
		os.Exit(1)
	}
	dataDir := storage.dataDir
	if mode == "storage-path" {
		absolute, err := filepath.Abs(dataDir)
		if err == nil {
			absolute, err = resolveExistingAncestor(absolute)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "unable to resolve storage path: check DATA_DIR directory access")
			os.Exit(1)
		}
		fmt.Println(absolute)
		return
	}
	logger.Info("storage directory validated", "data_directory", dataDir, "railway_persistent_volume_checked", storage.railway)
	store, err := OpenStore(dataDir)
	if err != nil {
		logger.Error("database initialization failed")
		os.Exit(1)
	}
	defer store.Close()
	_ = os.Chmod(filepath.Join(dataDir, "app.db"), 0o600)
	placeholderPassword, err := newYouTubeOpaqueToken()
	if err != nil {
		logger.Error("initial user setup failed")
		os.Exit(1)
	}
	initialHash, err := hashPassword(placeholderPassword)
	if err != nil || store.EnsureUser(bootstrapUsername, initialHash) != nil {
		logger.Error("initial user setup failed")
		os.Exit(1)
	}
	if err := store.RetireLegacyBootstrapPassword(bootstrapUsername, legacyBootstrapPassword, initialHash); err != nil {
		logger.Error("initial user setup failed")
		os.Exit(1)
	}
	if mode == "recovery-code" {
		hasPassword, passwordErr := store.HasPassword(recoveryUsername)
		code, codeErr := generateRecoveryCode()
		if passwordErr != nil || !hasPassword || codeErr != nil || store.CreateRecoveryCode(recoveryUsername, recoveryCodeHash(code), time.Now().Add(recoveryCodeLifetime).Unix()) != nil {
			fmt.Fprintln(os.Stderr, "unable to generate recovery code")
			os.Exit(1)
		}
		fmt.Printf("One-time recovery code: %s\nExpires in 15 minutes. Generating another code invalidates this one.\n", code)
		return
	}
	if mode == "invite-code" {
		code, codeErr := generateRecoveryCode()
		now := time.Now()
		if codeErr != nil || store.CreateAuthInvite(authInviteCodeHash(code), now.Unix(), now.Add(authInviteLifetime).Unix()) != nil {
			fmt.Fprintln(os.Stderr, "unable to generate invitation code")
			os.Exit(1)
		}
		fmt.Printf("One-time invitation code: %s\nExpires in 24 hours. Generating another code creates an additional invitation.\n", code)
		return
	}
	security, err := NewSecurity(store)
	if err != nil {
		logger.Error("security initialization failed")
		os.Exit(1)
	}
	if apiKey := strings.TrimSpace(os.Getenv("OPENROUTER_API_KEY")); apiKey != "" {
		if _, err := store.Setting(apiKeySetting); err != nil {
			encrypted, encryptErr := security.Encrypt(apiKey)
			if encryptErr != nil || store.SetSetting(apiKeySetting, encrypted) != nil {
				logger.Error("API key bootstrap failed")
				os.Exit(1)
			}
		}
	}

	server := &http.Server{
		Addr:              "0.0.0.0:8080",
		Handler:           NewDashboardHandler(store, security, logger),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       60 * time.Second,
	}
	workerContext, stopWorker := context.WithCancel(context.Background())
	defer stopWorker()
	go NewProcessor(store, security, logger).Run(workerContext)

	go func() {
		logger.Info("server started", "address", "http://0.0.0.0:8080")
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server failed", "error", err)
			os.Exit(1)
		}
	}()

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	<-signals
	stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(stop); err != nil {
		logger.Error("server shutdown failed", "error", err)
	}
}

func parseRuntimeCommand(args []string) (mode, recoveryUsername string, ok bool) {
	recoveryUsername = bootstrapUsername
	switch {
	case len(args) == 0:
		return "", recoveryUsername, true
	case len(args) == 1 && (args[0] == "recovery-code" || args[0] == "invite-code" || args[0] == "storage-path"):
		return args[0], recoveryUsername, true
	case len(args) == 2 && args[0] == "recovery-code" && strings.TrimSpace(args[1]) != "":
		return args[0], strings.TrimSpace(args[1]), true
	default:
		return "", recoveryUsername, false
	}
}

package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"scansnap-api/internal/config"
	"scansnap-api/internal/convert"
	"scansnap-api/internal/httperr"
	"scansnap-api/internal/scanner"
)

//go:embed openapi.yaml
var openapiYAML []byte

type healthResponse struct {
	Status string `json:"status"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, healthResponse{Status: "ok"})
}

func handleOpenAPI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(openapiYAML)
}

func decodeScanRequest(w http.ResponseWriter, r *http.Request) (*scanner.ScanRequest, *httperr.AppError) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, httperr.BadRequest(fmt.Sprintf("failed to read request body: %v", err))
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return &scanner.ScanRequest{}, nil
	}

	var req scanner.ScanRequest
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return nil, httperr.BadRequest(fmt.Sprintf("invalid JSON body: %v", err))
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, httperr.BadRequest("invalid JSON body: unexpected trailing data")
	}
	return &req, nil
}

func main() {
	cfg, err := config.LoadFromEnv()
	if err != nil {
		slog.Error("failed to load config", "error", err)
		os.Exit(1)
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: cfg.LogLevel,
	}))
	slog.SetDefault(logger)

	runner := scanner.NewExecRunner(cfg.ScanimageBin)
	svc := scanner.NewService(
		runner,
		cfg.DeviceName,
		cfg.DevicePrefix,
		cfg.StatusTimeout,
		cfg.ScanTimeout,
		cfg.MaxPagesLimit,
	)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", handleHealth)
	mux.HandleFunc("GET /openapi.yaml", handleOpenAPI)
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, svc.Status(r.Context()))
	})
	mux.HandleFunc("GET /options", func(w http.ResponseWriter, r *http.Request) {
		resp, appErr := svc.Options(r.Context())
		if appErr != nil {
			appErr.WriteJSON(w)
			return
		}
		writeJSON(w, http.StatusOK, resp)
	})
	mux.HandleFunc("POST /scan", func(w http.ResponseWriter, r *http.Request) {
		req, appErr := decodeScanRequest(w, r)
		if appErr != nil {
			appErr.WriteJSON(w)
			return
		}
		res, appErr := svc.Scan(r.Context(), req)
		if appErr != nil {
			appErr.WriteJSON(w)
			return
		}
		out, err := convert.EncodePages(
			res.Pages,
			req.EffectiveFormat(),
			req.EffectiveResolution(),
			req.EffectiveJPEGQuality(),
			req.PDFLossless,
		)
		if err != nil {
			httperr.Internal(fmt.Sprintf("failed to encode output: %v", err)).WriteJSON(w)
			return
		}
		disposition := fmt.Sprintf("attachment; filename=%q", out.Filename)
		if out.Inline {
			disposition = fmt.Sprintf("inline; filename=%q", out.Filename)
		}
		w.Header().Set("Content-Type", out.ContentType)
		w.Header().Set("Content-Disposition", disposition)
		w.Header().Set("X-Scan-Source", res.Source)
		w.Header().Set("X-Scan-Pages", strconv.Itoa(len(res.Pages)))
		w.Header().Set("X-Scan-Duration-Ms", strconv.FormatInt(res.DurationMs, 10))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(out.Bytes)
	})

	handler := cfg.AllowedCIDRs.Middleware(mux)

	listener, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		slog.Error("failed to listen", "addr", cfg.ListenAddr, "error", err)
		os.Exit(1)
	}

	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		slog.Info("shutdown signal received")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			slog.Error("graceful shutdown failed", "error", err)
		}
	}()

	slog.Info("scansnap-api listening", "addr", listener.Addr().String())
	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("server failed", "error", err)
		os.Exit(1)
	}
}

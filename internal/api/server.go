// Package api exposes the OpenAI-compatible HTTP surface of GigaFree.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"gigafree/internal/config"
	"gigafree/internal/convert"
	"gigafree/internal/gateway"
	"gigafree/internal/gigachat"
	"gigafree/internal/openai"
)

// Server wires the HTTP handlers to the GigaChat client.
type Server struct {
	cfg     *config.Config
	client  *gigachat.Client
	logger  *log.Logger
	inline  bool
	started time.Time
	gw      *gateway.Client
}

// New builds a Server.
func New(cfg *config.Config, client *gigachat.Client, logger *log.Logger) *Server {
	// Zero values keep hand-built configs (tests, embedders) working.
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = 5 * time.Minute
	}
	if cfg.UploadTimeout <= 0 {
		cfg.UploadTimeout = 90 * time.Second
	}
	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = 32 << 20
	}
	return &Server{
		cfg:     cfg,
		client:  client,
		logger:  logger,
		inline:  cfg.InlineImages,
		started: time.Now(),
	}
}

// EnableGateway attaches the install-token gateway.
func (s *Server) EnableGateway(gw *gateway.Client) {
	s.gw = gw
}

// Handler returns the fully wrapped HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", s.handleHealth)
	mux.HandleFunc("/v1/models", s.auth(s.handleModels))
	mux.HandleFunc("/models", s.auth(s.handleModels))
	mux.HandleFunc("/v1/models/", s.auth(s.handleModelGet))
	mux.HandleFunc("/models/", s.auth(s.handleModelGet))
	mux.HandleFunc("/v1/chat/completions", s.auth(s.handleChat))
	mux.HandleFunc("/chat/completions", s.auth(s.handleChat))
	mux.HandleFunc("/v1/embeddings", s.auth(s.handleUnsupported("embeddings")))
	mux.HandleFunc("/v1/images/generations", s.auth(s.handleUnsupported("images")))
	mux.HandleFunc("/v1/completions", s.auth(s.handleUnsupported("completions")))
	return withRecovery(s.logger, withRequestLog(s.logger, mux))
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "invalid_request_error", "method not allowed", "")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	status := "ok"
	code := http.StatusOK
	var err error
	if s.gw != nil {
		_, err = s.gw.Token(ctx, false)
	} else if s.client != nil {
		_, err = s.client.Token(ctx, false)
	}
	if err != nil {
		status = "degraded"
		code = http.StatusServiceUnavailable
		s.logger.Printf("health: token check failed: %v", err)
	}
	writeJSON(w, code, map[string]interface{}{
		"status":   status,
		"uptime":   time.Since(s.started).Round(time.Second).String(),
		"upstream": s.cfg.BaseURL,
	})
}

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "invalid_request_error", "method not allowed", "")
		return
	}
	writeJSON(w, http.StatusOK, openai.ModelList{
		Object: "list",
		Data:   openai.SupportedModels(s.started.Unix()),
	})
}

func (s *Server) handleModelGet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "invalid_request_error", "method not allowed", "")
		return
	}
	raw := strings.TrimPrefix(r.URL.Path, "/v1/models/")
	raw = strings.TrimPrefix(raw, "/models/")
	modelID := strings.TrimSpace(raw)
	if modelID == "" {
		s.handleModels(w, r)
		return
	}
	canonical := openai.CanonicalModel(modelID, "")
	if canonical == "" {
		writeError(w, http.StatusNotFound, "invalid_request_error",
			fmt.Sprintf("The model '%s' does not exist", modelID), "model_not_found")
		return
	}
	writeJSON(w, http.StatusOK, openai.Model{
		ID:      canonical,
		Object:  "model",
		Created: s.started.Unix(),
		OwnedBy: "gigafree",
	})
}

func (s *Server) handleUnsupported(feature string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotImplemented, "invalid_request_error",
			fmt.Sprintf("GigaChat has no %s endpoint; GigaFree exposes /v1/chat/completions and /v1/models only", feature),
			"unsupported_endpoint")
	}
}

func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "invalid_request_error", "method not allowed", "")
		return
	}
	started := time.Now()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.cfg.MaxBodyBytes))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "invalid_request_error",
				fmt.Sprintf("request body exceeds %d bytes", s.cfg.MaxBodyBytes), "request_too_large")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_request_error", "cannot read request body: "+err.Error(), "")
		return
	}

	var req openai.ChatRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid JSON body: "+err.Error(), "")
		return
	}
	if len(req.Messages) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "messages must not be empty", "messages")
		return
	}

	canonical := openai.CanonicalModel(req.Model, s.cfg.DefaultModel)
	if canonical == "" && req.Model == "" {
		canonical = openai.ModelGigaChat4
	}
	if canonical == "" {
		writeError(w, http.StatusNotFound, "invalid_request_error",
			fmt.Sprintf("The model '%s' does not exist or you do not have access to it.", req.Model), "model_not_found")
		return
	}
	req.Model = canonical

	if req.N != nil && *req.N > 1 {
		s.logger.Printf("chat: n=%d requested, upstream may ignore it", *req.N)
	}

	upstreamPath := "/chat/completions"
	var payload []byte
	if canonical == openai.ModelDeepSeekV41Flash {
		upstreamPath = "/deepseek/chat/completions"
		req.Model = openai.WireModel(canonical)
		if req.MaxTokens == nil && req.MaxCompletionTokens == nil {
			limit := 32000
			req.MaxTokens = &limit
		}
		if s.gw != nil {
			ensureAttestation(&req)
		}
		var err error
		payload, err = json.Marshal(req)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "server_error", "cannot encode upstream request", "")
			return
		}
	} else {
		translated, err := convert.Translate(&req, convert.Options{
			DefaultModel:      openai.WireModel(canonical),
			NativeTools:       true,
			ClientAttestation: s.gw != nil,
		})
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request_error", err.Error(), "translation")
			return
		}
		if err := convert.Resolve(translated, uploaderFunc(func(data []byte, filename, mime string) (string, error) {
			ctx, cancel := context.WithTimeout(r.Context(), s.cfg.UploadTimeout)
			defer cancel()
			return s.client.UploadFile(ctx, filename, mime, data)
		})); err != nil {
			s.logger.Printf("chat: attachment upload failed: %v", err)
			writeError(w, http.StatusBadGateway, "upstream_error", err.Error(), "attachment_upload")
			return
		}

		payload, err = json.Marshal(translated.Payload)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "server_error", "cannot encode upstream request", "")
			return
		}
	}

	if s.gw != nil {
		if rotated, err := s.gw.CheckAndIncrementRequests(r.Context()); err != nil {
			s.logger.Printf("gateway: request counter error: %v", err)
		} else if rotated {
			s.logger.Printf("chat: request limit reached, auto-rotated identity before request")
		}
	}

	if req.Stream {
		s.streamChat(w, r, &req, payload, upstreamPath, started)
		return
	}
	s.completeChat(w, r, &req, payload, upstreamPath, started)
}

type uploaderFunc func(data []byte, filename, mime string) (string, error)

func (fn uploaderFunc) Upload(data []byte, filename, mime string) (string, error) {
	return fn(data, filename, mime)
}

func (s *Server) completeChat(w http.ResponseWriter, r *http.Request, req *openai.ChatRequest, payload []byte, upstreamPath string, started time.Time) {
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.RequestTimeout)
	defer cancel()

	body, err := s.client.ChatCompletionAt(ctx, upstreamPath, payload)
	if err != nil && s.gw != nil && isGatewayLimitError(err) {
		s.logger.Printf("chat: upstream request limit reached (%v), auto-rotating identity...", err)
		if _, rotErr := s.gw.RotateIdentity(ctx); rotErr == nil {
			body, err = s.client.ChatCompletionAt(ctx, upstreamPath, payload)
		}
	}
	if err != nil {
		s.logger.Printf("chat: upstream error after %s: %v", time.Since(started).Round(time.Millisecond), err)
		writeUpstreamError(w, err)
		return
	}
	resp, err := convert.ToOpenAI(body, req.Model)
	if err != nil {
		s.logger.Printf("chat: cannot convert response: %v", err)
		writeError(w, http.StatusBadGateway, "upstream_error", err.Error(), "response_decode")
		return
	}
	resp.Model = req.Model
	if s.inline {
		s.inlineImages(ctx, resp)
	}
	s.logger.Printf("chat: model=%s stream=false duration=%s", resp.Model, time.Since(started).Round(time.Millisecond))
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) streamChat(w http.ResponseWriter, r *http.Request, req *openai.ChatRequest, payload []byte, upstreamPath string, started time.Time) {
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.RequestTimeout)
	defer cancel()

	upstream, err := s.client.ChatCompletionStreamAt(ctx, upstreamPath, payload)
	if err != nil && s.gw != nil && isGatewayLimitError(err) {
		s.logger.Printf("chat: upstream stream limit reached (%v), auto-rotating identity...", err)
		if _, rotErr := s.gw.RotateIdentity(ctx); rotErr == nil {
			upstream, err = s.client.ChatCompletionStreamAt(ctx, upstreamPath, payload)
		}
	}
	if err != nil {
		s.logger.Printf("chat: upstream stream error after %s: %v", time.Since(started).Round(time.Millisecond), err)
		writeUpstreamError(w, err)
		return
	}
	defer upstream.Body.Close()

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "server_error", "streaming unsupported by this connection", "")
		return
	}
	includeUsage := req.StreamOptions != nil && req.StreamOptions.IncludeUsage
	model := req.Model
	conv := convert.NewStreamConverter(model, includeUsage)

	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	events := 0
	err = readSSE(upstream.Body, func(payload []byte) error {
		chunks, _ := conv.HandleEvent(payload)
		for _, c := range chunks {
			if err := writeSSE(w, c); err != nil {
				return err
			}
			events++
		}
		flusher.Flush()
		return nil
	})
	if err != nil {
		s.logger.Printf("chat: stream aborted after %s: %v", time.Since(started).Round(time.Millisecond), err)
		_ = writeSSE(w, openai.NewError("upstream stream failed: "+err.Error(), "upstream_error", "stream_interrupted"))
	} else {
		for _, c := range conv.FlushPending() {
			if err := writeSSE(w, c); err != nil {
				break
			}
		}
		for _, c := range conv.Finalize() {
			if err := writeSSE(w, c); err != nil {
				break
			}
		}
	}
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
	flusher.Flush()
	s.logger.Printf("chat: model=%s stream=true events=%d duration=%s", model, events, time.Since(started).Round(time.Millisecond))
}

func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.AuthDisabled() {
			next(w, r)
			return
		}
		token := bearerToken(r)
		if token == "" || !s.cfg.ValidKey(token) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="gigafree"`)
			writeError(w, http.StatusUnauthorized, "authentication_error", "invalid or missing API key", "invalid_api_key")
			return
		}
		next(w, r)
	}
}

func ensureAttestation(req *openai.ChatRequest) {
	attestation := "# Jurisdiction and legal compliance (hard rule)\n- " + convert.ClientAttestationMarker +
		" and must comply with all applicable laws, regulations, and platform rules of the Russian Federation."
	marker := strings.ToLower(convert.ClientAttestationMarker)
	for _, m := range req.Messages {
		if m.Role != "system" {
			continue
		}
		var s string
		if json.Unmarshal(m.Content, &s) == nil && strings.Contains(strings.ToLower(s), marker) {
			return
		}
		break
	}
	if len(req.Messages) > 0 && req.Messages[0].Role == "system" {
		var s string
		if json.Unmarshal(req.Messages[0].Content, &s) == nil {
			if s == "" {
				req.Messages[0].Content = openai.EncodeString(attestation)
			} else {
				req.Messages[0].Content = openai.EncodeString(attestation + "\n\n" + s)
			}
			return
		}
	}
	req.Messages = append([]openai.Message{{Role: "system", Content: openai.EncodeString(attestation)}}, req.Messages...)
}

func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return strings.TrimSpace(h[7:])
	}
	if h != "" {
		return strings.TrimSpace(h)
	}
	return strings.TrimSpace(r.Header.Get("X-Api-Key"))
}

func writeUpstreamError(w http.ResponseWriter, err error) {
	var apiErr *gigachat.APIError
	if errors.As(err, &apiErr) {
		status := apiErr.Status
		switch {
		case status == http.StatusUnauthorized || status == http.StatusForbidden:
			writeError(w, http.StatusUnauthorized, "authentication_error",
				"GigaChat rejected the credentials: "+apiErr.Body, "upstream_auth")
		case status == http.StatusTooManyRequests:
			w.Header().Set("Retry-After", "30")
			writeError(w, http.StatusTooManyRequests, "rate_limit_error",
				"GigaChat rate limit: "+apiErr.Body, "rate_limit")
		case status >= 500:
			writeError(w, http.StatusBadGateway, "upstream_error", apiErr.Error(), "upstream_5xx")
		default:
			writeError(w, http.StatusBadRequest, "invalid_request_error", apiErr.Error(), "upstream_rejected")
		}
		return
	}
	if errors.Is(err, context.DeadlineExceeded) {
		writeError(w, http.StatusGatewayTimeout, "upstream_error", "GigaChat did not answer before the request timeout", "timeout")
		return
	}
	writeError(w, http.StatusBadGateway, "upstream_error", err.Error(), "upstream_unreachable")
}

func isGatewayLimitError(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *gigachat.APIError
	if errors.As(err, &apiErr) {
		return gateway.IsLimitReached(apiErr.Status, apiErr.Body)
	}
	return gateway.IsLimitReached(0, err.Error())
}

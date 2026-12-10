package models

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/mark3labs/kit/internal/httpclient"
)

const defaultModelsURL = "https://models.dev/api.json?type=all"

// UpdateModelsOptions selects the catalog source. Empty uses KIT_MODELS_URL or models.dev.
type UpdateModelsOptions struct {
	Source string
}

// UpdateModelsStatus describes the committed update outcome.
type UpdateModelsStatus string

const (
	// UpdateModelsStatusUpdated means a new catalog was stored.
	UpdateModelsStatusUpdated UpdateModelsStatus = "updated"
	// UpdateModelsStatusNotModified means the server confirmed the cached catalog.
	UpdateModelsStatusNotModified UpdateModelsStatus = "not_modified"
	// UpdateModelsStatusReset means the cache was removed (or was already absent).
	UpdateModelsStatusReset UpdateModelsStatus = "reset"
)

// UpdateModelsResult reports imported catalog counts, not merged registry counts.
// Counts are zero for reset, where they are not applicable.
type UpdateModelsResult struct {
	Status        UpdateModelsStatus
	ProviderCount int
	ModelCount    int
}

// ModelsUpdateSource is a resolved source for the internal updater and CLI.
type ModelsUpdateSource struct {
	Location string
	HTTP     bool
	Reset    bool
}

// ResolveModelsUpdateSource applies source precedence without accessing the network.
func ResolveModelsUpdateSource(source string) (ModelsUpdateSource, error) {
	if source == "embedded" {
		return ModelsUpdateSource{Reset: true}, nil
	}
	network := strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://")
	if source == "" {
		source = os.Getenv("KIT_MODELS_URL")
		if source == "" {
			source = defaultModelsURL
		}
		network = true
	}
	if network {
		u, err := url.Parse(source)
		if err != nil {
			return ModelsUpdateSource{}, fmt.Errorf("invalid models URL: %w", err)
		}
		if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			return ModelsUpdateSource{}, fmt.Errorf("models URL must use HTTP(S) and have a host")
		}
	}
	return ModelsUpdateSource{Location: source, HTTP: network}, nil
}

func modelsUpdateContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, 30*time.Second)
}

// UpdateModels updates shared catalog storage without loading or refreshing a registry.
// Filesystem syscalls are not interruptible; cancellation after commit cannot undo it.
func UpdateModels(ctx context.Context, opts UpdateModelsOptions) (UpdateModelsResult, error) {
	if ctx == nil {
		return UpdateModelsResult{}, fmt.Errorf("models update requires a context")
	}
	if err := ctx.Err(); err != nil {
		return UpdateModelsResult{}, err
	}
	source, err := ResolveModelsUpdateSource(opts.Source)
	if err != nil {
		return UpdateModelsResult{}, err
	}
	if source.Reset {
		if err := removeCachedProviders(ctx); err != nil {
			return UpdateModelsResult{}, fmt.Errorf("failed to remove cache: %w", err)
		}
		return UpdateModelsResult{Status: UpdateModelsStatusReset}, nil
	}
	if source.HTTP {
		ctx, cancel := modelsUpdateContext(ctx)
		defer cancel()
		return fetchModels(ctx, source.Location)
	}
	data, err := os.ReadFile(source.Location)
	if err != nil {
		return UpdateModelsResult{}, fmt.Errorf("failed to read file: %w", err)
	}
	return importModels(ctx, data, "", "")
}

func sourceFingerprint(source string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(source)))
}

func fetchModels(ctx context.Context, source string) (UpdateModelsResult, error) {
	cached := loadCachedEnvelope()
	fingerprint := sourceFingerprint(source)
	conditional := cached.ETag != "" && cached.SourceFingerprint == fingerprint
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return UpdateModelsResult{}, fmt.Errorf("failed to create request: %w", err)
	}
	if conditional {
		req.Header.Set("If-None-Match", cached.ETag)
	}
	client := httpclient.WithUserAgent(nil, "")
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return fmt.Errorf("stopped after 10 redirects")
		}
		if req.URL.String() != source {
			req.Header.Del("If-None-Match")
		}
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return UpdateModelsResult{}, fmt.Errorf("failed to fetch models: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if err := ctx.Err(); err != nil {
		return UpdateModelsResult{}, err
	}
	if resp.StatusCode == http.StatusNotModified {
		if !conditional || resp.Request.Header.Get("If-None-Match") == "" {
			return UpdateModelsResult{}, fmt.Errorf("unsolicited models HTTP 304")
		}
		return catalogResult(UpdateModelsStatusNotModified, cached.Providers), nil
	}
	if resp.StatusCode != http.StatusOK {
		return UpdateModelsResult{}, fmt.Errorf("unexpected models HTTP status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return UpdateModelsResult{}, fmt.Errorf("failed to read response: %w", err)
	}
	// A redirected resource's validator does not belong to the original URL.
	etag := resp.Header.Get("ETag")
	if resp.Request.URL.String() != source {
		etag = ""
	}
	return importModels(ctx, data, etag, fingerprint)
}

func importModels(ctx context.Context, data []byte, etag, fingerprint string) (UpdateModelsResult, error) {
	providers, err := decodeModels(data)
	if err != nil {
		return UpdateModelsResult{}, err
	}
	if err := storeCachedEnvelope(ctx, cacheEnvelope{Version: cacheSchemaVersion, Providers: providers, ETag: etag, SourceFingerprint: fingerprint}); err != nil {
		return UpdateModelsResult{}, fmt.Errorf("failed to cache providers: %w", err)
	}
	return catalogResult(UpdateModelsStatusUpdated, providers), nil
}

func catalogResult(status UpdateModelsStatus, providers ModelsDBProviders) UpdateModelsResult {
	result := UpdateModelsResult{Status: status, ProviderCount: len(providers)}
	for _, p := range providers {
		result.ModelCount += len(p.Models)
	}
	return result
}

func validateCatalog(providers ModelsDBProviders) error {
	for key, p := range providers {
		if strings.TrimSpace(key) == "" || p.Models == nil {
			return fmt.Errorf("invalid provider %q: key and model map are required", key)
		}
		for model := range p.Models {
			if strings.TrimSpace(model) == "" {
				return fmt.Errorf("invalid blank model key in provider %q", key)
			}
		}
	}
	if catalogResult("", providers).ModelCount == 0 {
		return fmt.Errorf("model data contains no models")
	}
	return nil
}

// wireProvider mirrors modelsDBProvider with pointer map values so a single
// json.Unmarshal pass detects null provider and null model entries.
type wireProvider struct {
	ID     string                    `json:"id"`
	Env    []string                  `json:"env"`
	NPM    string                    `json:"npm"`
	API    string                    `json:"api,omitempty"`
	Name   string                    `json:"name"`
	Doc    string                    `json:"doc,omitempty"`
	Models map[string]*modelsDBModel `json:"models"`
}

type wireCacheEnvelope struct {
	Version           int                      `json:"version,omitempty"`
	ETag              string                   `json:"etag,omitempty"`
	SourceFingerprint string                   `json:"source_fingerprint,omitempty"`
	Providers         map[string]*wireProvider `json:"providers"`
}

func convertWireProviders(raw map[string]*wireProvider) (ModelsDBProviders, error) {
	if raw == nil {
		return nil, fmt.Errorf("failed to parse providers: null providers map")
	}
	providers := make(ModelsDBProviders, len(raw))
	modelCount := 0
	for key, p := range raw {
		if p == nil {
			return nil, fmt.Errorf("null provider %q", key)
		}
		if strings.TrimSpace(key) == "" || p.Models == nil {
			return nil, fmt.Errorf("invalid provider %q: key and model map are required", key)
		}
		modelsMap := make(map[string]modelsDBModel, len(p.Models))
		for modelKey, m := range p.Models {
			if m == nil {
				return nil, fmt.Errorf("null model %q", modelKey)
			}
			if strings.TrimSpace(modelKey) == "" {
				return nil, fmt.Errorf("invalid blank model key in provider %q", key)
			}
			modelsMap[modelKey] = *m
		}
		modelCount += len(modelsMap)
		providers[key] = modelsDBProvider{
			ID:     p.ID,
			Env:    p.Env,
			NPM:    p.NPM,
			API:    p.API,
			Name:   p.Name,
			Doc:    p.Doc,
			Models: modelsMap,
		}
	}
	if modelCount == 0 {
		return nil, fmt.Errorf("model data contains no models")
	}
	return providers, nil
}

// peekEnvelopeVersion reads a leading "version" field from a JSON object
// without decoding the rest of the payload. Returns (version, true) when
// "version" is the first object key and holds a valid integer.
func peekEnvelopeVersion(data []byte) (int, bool) {
	dec := jsontext.NewDecoder(bytes.NewReader(data))
	tok, err := dec.ReadToken()
	if err != nil || tok.Kind() != '{' {
		return 0, false
	}
	if dec.PeekKind() == '}' {
		return 0, false
	}
	key, err := dec.ReadToken()
	if err != nil || key.String() != "version" {
		return 0, false
	}
	val, err := dec.ReadValue()
	if err != nil {
		return 0, false
	}
	var v int
	if err := json.Unmarshal(val, &v); err != nil {
		return 0, false
	}
	return v, true
}

// decodeCachedEnvelope decodes and validates a on-disk cache envelope in a
// single pass over the provider data.
func decodeCachedEnvelope(data []byte) (cacheEnvelope, error) {
	if v, ok := peekEnvelopeVersion(data); ok && v != cacheSchemaVersion {
		return cacheEnvelope{}, fmt.Errorf("unsupported model cache version %d", v)
	}
	var wire wireCacheEnvelope
	if err := json.Unmarshal(data, &wire); err != nil {
		return cacheEnvelope{}, fmt.Errorf("failed to parse cache envelope: %w", err)
	}
	if wire.Version != cacheSchemaVersion {
		return cacheEnvelope{}, fmt.Errorf("unsupported model cache version %d", wire.Version)
	}
	providers, err := convertWireProviders(wire.Providers)
	if err != nil {
		return cacheEnvelope{}, err
	}
	return cacheEnvelope{
		Version:           wire.Version,
		ETag:              wire.ETag,
		SourceFingerprint: wire.SourceFingerprint,
		Providers:         providers,
	}, nil
}

func decodeStrictProviders(data []byte) (ModelsDBProviders, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, fmt.Errorf("failed to parse providers: expected JSON object")
	}
	var raw map[string]*wireProvider
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return nil, fmt.Errorf("failed to parse providers: %w", err)
	}
	return convertWireProviders(raw)
}

func decodeModels(data []byte) (ModelsDBProviders, error) {
	dec := jsontext.NewDecoder(bytes.NewReader(data))
	tok, err := dec.ReadToken()
	if err != nil || tok.Kind() != '{' {
		return nil, fmt.Errorf("failed to parse model data: expected JSON object")
	}

	var (
		hasProviders    bool
		hasEnvelopeMeta bool
		envVersion      int
		providersStart  int64
		providersEnd    int64
	)

	for dec.PeekKind() != '}' {
		keyTok, err := dec.ReadToken()
		if err != nil {
			return nil, fmt.Errorf("failed to parse model data: %w", err)
		}
		key := keyTok.String()
		switch key {
		case "version":
			hasEnvelopeMeta = true
			val, err := dec.ReadValue()
			if err != nil {
				return nil, fmt.Errorf("failed to parse cache envelope: %w", err)
			}
			if err := json.Unmarshal(val, &envVersion); err != nil {
				return nil, fmt.Errorf("failed to parse cache envelope: %w", err)
			}
		case "etag", "source_fingerprint":
			hasEnvelopeMeta = true
			val, err := dec.ReadValue()
			if err != nil {
				return nil, fmt.Errorf("failed to parse cache envelope: %w", err)
			}
			var s string
			if err := json.Unmarshal(val, &s); err != nil {
				return nil, fmt.Errorf("failed to parse cache envelope: %w", err)
			}
		case "providers":
			hasProviders = true
			providersStart = dec.InputOffset()
			if err := dec.SkipValue(); err != nil {
				return nil, fmt.Errorf("failed to parse cache envelope: %w", err)
			}
			providersEnd = dec.InputOffset()
		default:
			if err := dec.SkipValue(); err != nil {
				return nil, fmt.Errorf("failed to parse model data: %w", err)
			}
		}
	}
	if _, err := dec.ReadToken(); err != nil {
		return nil, fmt.Errorf("failed to parse model data: %w", err)
	}
	if _, err := dec.ReadToken(); err != io.EOF {
		return nil, fmt.Errorf("failed to parse model data: trailing data")
	}

	if hasProviders {
		if envVersion != cacheSchemaVersion {
			return nil, fmt.Errorf("unsupported model cache version %d", envVersion)
		}
		rawProviders := bytes.TrimSpace(data[providersStart:providersEnd])
		rawProviders = bytes.TrimPrefix(rawProviders, []byte{':'})
		return decodeStrictProviders(rawProviders)
	}
	if hasEnvelopeMeta {
		return nil, fmt.Errorf("model cache envelope is missing providers")
	}
	return decodeStrictProviders(data)
}

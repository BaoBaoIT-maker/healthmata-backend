package gemini

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	HeaderAPIKey      = "x-goog-api-key"
	HeaderContentType = "Content-Type"
	ContentTypeJSON   = "application/json"
	MaxErrorBodyBytes = 2048
)

var (
	ErrNotConfigured = errors.New("gemini API key is not configured")
	ErrEmptyResponse = errors.New("gemini returned empty candidate content")
)

// GenerateRequest configures a structured JSON generation call to Gemini REST API.
type GenerateRequest struct {
	SystemInstruction string
	UserPrompt        string
	ResponseSchema    any
	Temperature       float64
	MaxOutputTokens   int
}

// GenerateResult returns the raw JSON text and resolved model identifier.
type GenerateResult struct {
	JSONText string
	Model    string
}

// Client defines the minimal contract for calling Gemini structured generation.
type Client interface {
	IsConfigured() bool
	Model() string
	GenerateJSON(ctx context.Context, req GenerateRequest) (*GenerateResult, error)
}

type restClient struct {
	apiKey     string
	model      string
	baseURL    string
	httpClient *http.Client
}

// NewClient constructs a stdlib net/http Gemini REST API client.
func NewClient(apiKey, model, baseURL string, timeout time.Duration) Client {
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	return &restClient{
		apiKey:  strings.TrimSpace(apiKey),
		model:   strings.TrimSpace(model),
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		httpClient: &http.Client{
			Timeout: timeout,
		},
	}
}

func (c *restClient) IsConfigured() bool {
	return c != nil && c.apiKey != "" && c.model != "" && c.baseURL != ""
}

func (c *restClient) Model() string {
	if c == nil {
		return ""
	}
	return c.model
}

type apiPart struct {
	Text string `json:"text"`
}

type apiContent struct {
	Role  string    `json:"role,omitempty"`
	Parts []apiPart `json:"parts"`
}

type apiGenerationConfig struct {
	Temperature      float64 `json:"temperature"`
	MaxOutputTokens  int     `json:"maxOutputTokens,omitempty"`
	ResponseMimeType string  `json:"responseMimeType"`
	ResponseSchema   any     `json:"responseSchema,omitempty"`
}

type apiRequestBody struct {
	SystemInstruction *apiContent         `json:"systemInstruction,omitempty"`
	Contents          []apiContent        `json:"contents"`
	GenerationConfig  apiGenerationConfig `json:"generationConfig"`
}

type apiResponseBody struct {
	Candidates []struct {
		Content struct {
			Parts []apiPart `json:"parts"`
		} `json:"content"`
	} `json:"candidates"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error,omitempty"`
}

func (c *restClient) GenerateJSON(ctx context.Context, req GenerateRequest) (*GenerateResult, error) {
	if !c.IsConfigured() {
		return nil, ErrNotConfigured
	}

	payload := apiRequestBody{
		Contents: []apiContent{
			{
				Role:  "user",
				Parts: []apiPart{{Text: req.UserPrompt}},
			},
		},
		GenerationConfig: apiGenerationConfig{
			Temperature:      req.Temperature,
			MaxOutputTokens:  req.MaxOutputTokens,
			ResponseMimeType: ContentTypeJSON,
			ResponseSchema:   req.ResponseSchema,
		},
	}
	if strings.TrimSpace(req.SystemInstruction) != "" {
		payload.SystemInstruction = &apiContent{
			Parts: []apiPart{{Text: req.SystemInstruction}},
		}
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal gemini request: %w", err)
	}

	endpoint := fmt.Sprintf("%s/models/%s:generateContent", c.baseURL, c.model)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("build gemini request: %w", err)
	}
	httpReq.Header.Set(HeaderContentType, ContentTypeJSON)
	httpReq.Header.Set(HeaderAPIKey, c.apiKey)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("gemini http call: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("read gemini response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := string(respBytes)
		if len(snippet) > MaxErrorBodyBytes {
			snippet = snippet[:MaxErrorBodyBytes]
		}
		return nil, fmt.Errorf("gemini HTTP %d: %s", resp.StatusCode, snippet)
	}

	var decoded apiResponseBody
	if err := json.Unmarshal(respBytes, &decoded); err != nil {
		return nil, fmt.Errorf("decode gemini response: %w", err)
	}
	if decoded.Error != nil {
		return nil, fmt.Errorf("gemini API error %d (%s): %s", decoded.Error.Code, decoded.Error.Status, decoded.Error.Message)
	}
	if len(decoded.Candidates) == 0 || len(decoded.Candidates[0].Content.Parts) == 0 {
		return nil, ErrEmptyResponse
	}

	text := strings.TrimSpace(decoded.Candidates[0].Content.Parts[0].Text)
	if text == "" {
		return nil, ErrEmptyResponse
	}
	return &GenerateResult{
		JSONText: text,
		Model:    c.model,
	}, nil
}

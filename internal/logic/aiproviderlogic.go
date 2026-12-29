package logic

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
	"base/internal/util"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

// ErrAIProviderNotFound 用户自定义 API 模型不存在或不属于当前用户。
var ErrAIProviderNotFound = errors.New("ai provider not found")

// AIProviderLogic 用户自定义 OpenAI 兼容 API 模型的增删改查（API Key 加密存储，永不回显）。
type AIProviderLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAIProviderLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AIProviderLogic {
	return &AIProviderLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *AIProviderLogic) List(owner string) (*types.AIProviderListResp, error) {
	if l.svcCtx.AIProviders == nil {
		return nil, fmt.Errorf("%w: ai provider store not initialized", ErrAIUnavailable)
	}
	rows, err := l.svcCtx.AIProviders.ListAIProviders(l.ctx, owner)
	if err != nil {
		return nil, err
	}
	items := make([]types.AIProviderResp, 0, len(rows))
	for i := range rows {
		items = append(items, aiProviderResp(&rows[i]))
	}
	return &types.AIProviderListResp{Items: items}, nil
}

func (l *AIProviderLogic) Create(owner string, req types.AIProviderReq) (*types.AIProviderResp, error) {
	if l.svcCtx.AIProviders == nil {
		return nil, fmt.Errorf("%w: ai provider store not initialized", ErrAIUnavailable)
	}
	name, baseURL, modelName, err := validateAIProviderReq(req, true, l.svcCtx.Config.Gateway.AllowPrivateEndpoints)
	if err != nil {
		return nil, err
	}
	enc, err := encryptAIProviderKey(req.APIKey, l.svcCtx.Config.Auth.Secret)
	if err != nil {
		return nil, fmt.Errorf("%w: cannot secure api key", ErrInvalidArgument)
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	row := &store.AIProviderRow{
		Owner: owner, Name: name, BaseURL: baseURL, Model: modelName, APIKeyEnc: enc, Enabled: enabled,
	}
	if err := l.svcCtx.AIProviders.CreateAIProvider(l.ctx, row); err != nil {
		if isUniqueViolation(err) {
			return nil, fmt.Errorf("%w: 模型名称已存在，请换一个名称", ErrConflict)
		}
		return nil, err
	}
	resp := aiProviderResp(row)
	return &resp, nil
}

func (l *AIProviderLogic) Update(owner string, id int64, req types.AIProviderReq) (*types.AIProviderResp, error) {
	if l.svcCtx.AIProviders == nil {
		return nil, fmt.Errorf("%w: ai provider store not initialized", ErrAIUnavailable)
	}
	row, err := l.svcCtx.AIProviders.GetAIProvider(l.ctx, id, owner)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrAIProviderNotFound
		}
		return nil, err
	}
	name, baseURL, modelName, err := validateAIProviderReq(req, false, l.svcCtx.Config.Gateway.AllowPrivateEndpoints)
	if err != nil {
		return nil, err
	}
	row.Name, row.BaseURL, row.Model = name, baseURL, modelName
	if strings.TrimSpace(req.APIKey) != "" {
		enc, encErr := encryptAIProviderKey(req.APIKey, l.svcCtx.Config.Auth.Secret)
		if encErr != nil {
			return nil, fmt.Errorf("%w: cannot secure api key", ErrInvalidArgument)
		}
		row.APIKeyEnc = enc
	}
	if req.Enabled != nil {
		row.Enabled = *req.Enabled
	}
	if err := l.svcCtx.AIProviders.UpdateAIProvider(l.ctx, row); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrAIProviderNotFound
		}
		if isUniqueViolation(err) {
			return nil, fmt.Errorf("%w: 模型名称已存在，请换一个名称", ErrConflict)
		}
		return nil, err
	}
	resp := aiProviderResp(row)
	return &resp, nil
}

func (l *AIProviderLogic) Delete(owner string, id int64) error {
	if l.svcCtx.AIProviders == nil {
		return fmt.Errorf("%w: ai provider store not initialized", ErrAIUnavailable)
	}
	err := l.svcCtx.AIProviders.DeleteAIProvider(l.ctx, id, owner)
	if errors.Is(err, store.ErrNotFound) {
		return ErrAIProviderNotFound
	}
	return err
}

func validateAIProviderReq(req types.AIProviderReq, requireKey, allowPrivate bool) (name, baseURL, modelName string, err error) {
	name = strings.TrimSpace(req.Name)
	if name == "" || len([]rune(name)) > 64 {
		return "", "", "", fmt.Errorf("%w: 模型名称不能为空且不超过 64 个字符", ErrInvalidArgument)
	}
	baseURL = strings.TrimRight(strings.TrimSpace(req.BaseURL), "/")
	if baseURL == "" || len(baseURL) > 512 {
		return "", "", "", fmt.Errorf("%w: Base URL 不能为空且不超过 512 个字符", ErrInvalidArgument)
	}
	// 兼容用户粘贴完整 /chat/completions 地址：统一还原为 Base URL，调用时再拼接路径。
	for strings.HasSuffix(strings.ToLower(baseURL), "/chat/completions") {
		baseURL = strings.TrimRight(baseURL[:len(baseURL)-len("/chat/completions")], "/")
	}
	u, parseErr := url.Parse(baseURL)
	if parseErr != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", "", "", fmt.Errorf("%w: Base URL 必须是 http(s)://host 形式的合法地址", ErrInvalidArgument)
	}
	if err := util.ValidateEndpointURL(baseURL, allowPrivate); err != nil {
		return "", "", "", fmt.Errorf("%w: Base URL 不被允许: %v", ErrInvalidArgument, err)
	}
	modelName = strings.TrimSpace(req.Model)
	if modelName == "" || len([]rune(modelName)) > 128 || strings.ContainsAny(modelName, "\r\n\t") {
		return "", "", "", fmt.Errorf("%w: 模型名不能为空且不超过 128 个字符", ErrInvalidArgument)
	}
	if requireKey && strings.TrimSpace(req.APIKey) == "" {
		return "", "", "", fmt.Errorf("%w: API Key 不能为空", ErrInvalidArgument)
	}
	if len(req.APIKey) > 4096 {
		return "", "", "", fmt.Errorf("%w: API Key 过长", ErrInvalidArgument)
	}
	return name, baseURL, modelName, nil
}

func aiProviderResp(p *store.AIProviderRow) types.AIProviderResp {
	return types.AIProviderResp{
		ID: p.ID, Name: p.Name, BaseURL: p.BaseURL, Model: p.Model,
		HasKey: p.APIKeyEnc != "", Enabled: p.Enabled,
		CreatedAt: p.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt: p.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "duplicate key")
}

func aiProviderCipherKey(secret string) []byte {
	if secret == "" {
		secret = "ml-platform-dev-ai-provider"
	}
	sum := sha256.Sum256([]byte("ml-platform:user-ai-provider:" + secret))
	return sum[:]
}

func encryptAIProviderKey(plain, secret string) (string, error) {
	plain = strings.TrimSpace(plain)
	if plain == "" {
		return "", errors.New("empty api key")
	}
	block, err := aes.NewCipher(aiProviderCipherKey(secret))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plain), nil)
	return base64.RawStdEncoding.EncodeToString(sealed), nil
}

func decryptAIProviderKey(encoded, secret string) (string, error) {
	raw, err := base64.RawStdEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(aiProviderCipherKey(secret))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("invalid ciphertext")
	}
	nonce, data := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, data, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// customAIResponse 用户自定义 API 模型调用结果。
type customAIResponse struct {
	Content          string
	Model            string
	LatencyMs        float64
	PromptTokens     int
	CompletionTokens int
}

// callCustomProvider 调用用户接入的 OpenAI 兼容 /chat/completions。
// 安全约束：API Key 只放在 Authorization 头，不写日志、不出现在错误信息中。
func (l *AIAssistLogic) callCustomProvider(ctx context.Context, provider *store.AIProviderRow, messages []types.ChatMessage, temperature *float64, maxTokens int) (*customAIResponse, error) {
	if provider == nil || !provider.Enabled {
		return nil, fmt.Errorf("%w: 自定义模型已停用", ErrInvalidArgument)
	}
	apiKey, err := decryptAIProviderKey(provider.APIKeyEnc, l.svcCtx.Config.Auth.Secret)
	if err != nil {
		return nil, fmt.Errorf("%w: 自定义模型密钥无法解密，请重新保存配置", ErrAIUnavailable)
	}
	payload := map[string]any{
		"model":      provider.Model,
		"messages":   messages,
		"max_tokens": maxTokens,
		"stream":     false,
	}
	if temperature != nil {
		payload["temperature"] = *temperature
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	endpoint := strings.TrimRight(provider.BaseURL, "/") + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("invalid provider endpoint")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	start := time.Now()
	allowPrivate := l.svcCtx.Config.Gateway.AllowPrivateEndpoints
	// 存储的历史 Base URL 在每次调用前按当前策略复验，并通过安全客户端在建连阶段再次校验实际 IP。
	if err := util.ValidateEndpointURL(provider.BaseURL, allowPrivate); err != nil {
		return nil, fmt.Errorf("%w: 自定义模型 endpoint 不被允许: %v", ErrInvalidArgument, err)
	}
	client := util.NewSafeHTTPClient(30*time.Second, allowPrivate)
	client.Transport = otelhttp.NewTransport(client.Transport)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("custom model request failed: %v", sanitizeUpstreamError(err, apiKey))
	}
	defer resp.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if readErr != nil {
		return nil, fmt.Errorf("custom model read response failed")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("custom model upstream HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("custom model returned invalid json")
	}
	if len(parsed.Choices) == 0 || strings.TrimSpace(parsed.Choices[0].Message.Content) == "" {
		return nil, fmt.Errorf("custom model returned empty response")
	}
	outModel := parsed.Model
	if outModel == "" {
		outModel = provider.Model
	}
	return &customAIResponse{
		Content:          parsed.Choices[0].Message.Content,
		Model:            outModel,
		LatencyMs:        float64(time.Since(start).Milliseconds()),
		PromptTokens:     parsed.Usage.PromptTokens,
		CompletionTokens: parsed.Usage.CompletionTokens,
	}, nil
}

func sanitizeUpstreamError(err error, apiKey string) string {
	msg := err.Error()
	if apiKey != "" {
		msg = strings.ReplaceAll(msg, apiKey, "***")
	}
	if len(msg) > 200 {
		msg = msg[:200]
	}
	return msg
}

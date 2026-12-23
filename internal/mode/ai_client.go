package mode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/oekit/concurrency/retry"

	"github.com/tuxbuddy/ai-agent/internal/net/ssrfguard"
)

// AIServiceClient 是 ai-service 的远端客户端（issue #3 managed 模式）。
//
// 覆盖 ai-service /api/v2/ai 现有面：
//
//	POST /api/v2/ai/chat            —— SSE 对话流（managed 模式的模型来源）
//	GET  /api/v2/ai/sessions        —— 远端会话列表
//	GET  /api/v2/ai/sessions/detail —— 远端会话详情 + 消息回放
//	POST /api/v2/ai/chat/cancel     —— 取消进行中的回合
//
// 鉴权对齐 ai-service JWTFilter 提取顺序中的 Authorization 头：
// 「Authorization: Bearer <token>」。出站统一经 internal/net/ssrfguard
// 防护（DNS 解析层复检，防 DNS rebinding）。
type AIServiceClient struct {
	baseURL string
	token   string
	http    *http.Client

	// maxReconnects SSE 断线后的最大重连次数；backoff 初始间隔。
	maxReconnects int
	backoff       time.Duration
}

// NewAIServiceClient 构造 ai-service 客户端。baseURL 需含 scheme
// （http/https）；出站 HTTP 客户端经 ssrfguard.WrapHTTPClient 注入防护。
func NewAIServiceClient(cfg AIServiceConfig, guard ssrfguard.Config) (*AIServiceClient, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("ai_service.base_url 未配置")
	}
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		return nil, fmt.Errorf("ai_service.base_url 必须以 http(s) 开头，当前 %q", cfg.BaseURL)
	}
	client := &http.Client{Timeout: TimeoutDuration(cfg.TimeoutSec)}
	ssrfguard.WrapHTTPClient(client, guard)
	return &AIServiceClient{
		baseURL:       base,
		token:         cfg.Token,
		http:          client,
		maxReconnects: 3,
		backoff:       500 * time.Millisecond,
	}, nil
}

// BaseURL 返回归一化后的服务地址（测试与日志用）。
func (c *AIServiceClient) BaseURL() string { return c.baseURL }

// aiEnvelope 对齐 ai-service 统一信封 {"code":0,"msg":"","data":...}。
type aiEnvelope struct {
	Code int             `json:"code" yaml:"code"`
	Msg  string          `json:"msg" yaml:"msg"`
	Data json.RawMessage `json:"data,omitempty" yaml:"data,omitempty"`
}

// newAIRequest 组装带鉴权头的请求。ctx 贯穿取消语义（SSE 流跟随 ctx）。
func (c *AIServiceClient) newAIRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/event-stream")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	return req, nil
}

// decodeEnvelope 解包统一信封；code != 0 视为业务错误。
func decodeEnvelope(resp *http.Response, wOut any) error {
	defer func() { _, _ = io.Copy(io.Discard, resp.Body); _ = resp.Body.Close() }()
	var env aiEnvelope
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return fmt.Errorf("ai-service 响应解析失败(HTTP %d): %w", resp.StatusCode, err)
	}
	if env.Code != 0 {
		return fmt.Errorf("ai-service 业务错误 code=%d msg=%s", env.Code, env.Msg)
	}
	if wOut != nil && len(env.Data) > 0 {
		if err := json.Unmarshal(env.Data, wOut); err != nil {
			return fmt.Errorf("ai-service data 字段解析失败: %w", err)
		}
	}
	return nil
}

// ---------- 对话流（SSE） ----------

// ChatMessage 对齐 ai-service chat.ClientMessage 的最小子集。
type ChatMessage struct {
	Role    string `json:"role" yaml:"role"`
	Content string `json:"content" yaml:"content"`
}

// ChatRequest 对齐 ai-service chat.ChatRequest 的最小可用子集。
type ChatRequest struct {
	// SessionID 远端会话 ID；空串 = 由服务端新建（响应首个 data 事件回传）。
	SessionID string `json:"session_id,omitempty" yaml:"session_id,omitempty"`
	// Messages 本轮输入（managed 模式下通常只带一条 user 消息；
	// 多轮上下文由 ai-service 服务端会话存储维护）。
	Messages []ChatMessage `json:"messages,omitempty" yaml:"messages,omitempty"`
	// Stream 缺省即 SSE；显式置 true 以防服务端默认变化。
	Stream *bool `json:"stream,omitempty" yaml:"stream,omitempty"`
	// Context 自由上下文（hybrid/managed 诊断上下文注入点，如主机资产摘要）。
	Context map[string]any `json:"context,omitempty" yaml:"context,omitempty"`
}

// StreamEvent 是解析后的一条 SSE 事件。
type StreamEvent struct {
	// Event 事件名（data / token_usage / user_confirm / retrieval ...，
	// 单源 ai-service chat/events.go）。
	Event string
	// Data 事件负载（已解析的 JSON；注释帧/无负载事件为 nil）。
	Data json.RawMessage
	// ID 事件 id（SSE id: 字段）。ai-service 当前不发送 id 帧，字段
	// 保留用于 Last-Event-ID 重连协议——一旦服务端补上即可生效。
	ID string
}

// ErrStreamDisconnected 表示 SSE 流在收到任何事件前中断（可重连）。
var ErrStreamDisconnected = fmt.Errorf("sse stream disconnected before completion")

// ChatStream 发起 managed 对话回合：POST /api/v2/ai/chat 并流式解析 SSE。
//
// 重连语义：
//   - 仅当连接在收到任何事件之前失败（首字节前网络错误 / 非 200）才重连；
//     收到事件后的断流不自动重放（重放会导致回合重复执行），向上返回错误
//     由调用方决定续跑（ai-service 侧会话状态在服务端，不丢）。
//   - 重连携带 Last-Event-ID（若服务端曾发送 id: 帧）。当前 ai-service 不
//     发送 id 帧，该字段为协议前向兼容预留（见 docs/modes.md 的已知边界）。
//
// onEvent 返回 error 时中止流并透传（UI 取消路径）。
// 返回最终回合的 session_id（来自首个 data prelude 或 X-Session-Id 头）。
func (c *AIServiceClient) ChatStream(ctx context.Context, req ChatRequest, onEvent func(StreamEvent) error) (string, error) {
	if req.Stream != nil && !*req.Stream {
		return "", fmt.Errorf("ChatStream 要求 stream=true（非流式请用 ChatNonStream）")
	}
	if req.Stream == nil {
		yes := true
		req.Stream = &yes
	}

	body, err := json.Marshal(req)
	if err != nil {
		return "", fmt.Errorf("序列化 chat 请求失败: %w", err)
	}

	var (
		sessionID   string
		lastEventID string
		attempts    int
	)
	for {
		r, err := c.newAIRequest(ctx, http.MethodPost, "/api/v2/ai/chat", bytes.NewReader(body))
		if err != nil {
			return sessionID, err
		}
		if lastEventID != "" {
			// SSE 断线续传协议头；服务端未实现时会被忽略。
			r.Header.Set("Last-Event-ID", lastEventID)
		}

		resp, err := c.http.Do(r)
		if err != nil {
			if ctx.Err() != nil {
				return sessionID, ctx.Err()
			}
			if attempts >= c.maxReconnects {
				return sessionID, fmt.Errorf("ai-service 连接失败(重试 %d 次): %w", attempts, err)
			}
			attempts++
			if sleep := c.sleepBackoff(ctx, attempts); sleep {
				continue
			}
			return sessionID, ctx.Err()
		}

		if resp.StatusCode != http.StatusOK {
			envErr := decodeEnvelope(resp, nil)
			// 非 200 属于确定性失败（鉴权/参数/服务不可用），重连无意义，
			// 但首回合的瞬时 5xx 仍值得退避重试。
			if resp.StatusCode >= 500 && attempts < c.maxReconnects {
				attempts++
				if sleep := c.sleepBackoff(ctx, attempts); sleep {
					continue
				}
				return sessionID, ctx.Err()
			}
			return sessionID, fmt.Errorf("ai-service /chat HTTP %d: %w", resp.StatusCode, envErr)
		}

		// X-Session-Id 头优先（服务端在 SSE 头里总是回传）。
		if sid := resp.Header.Get("X-Session-Id"); sid != "" {
			sessionID = sid
		}

		gotEvent, err := parseSSE(resp.Body, func(ev StreamEvent) error {
			if ev.ID != "" {
				lastEventID = ev.ID
			}
			if ev.Event == "data" && sessionID == "" {
				// 首个 data prelude 携带 session_id。
				var prelude struct {
					SessionID string `json:"session_id" yaml:"session_id"`
				}
				if json.Unmarshal(ev.Data, &prelude) == nil && prelude.SessionID != "" {
					sessionID = prelude.SessionID
				}
			}
			return onEvent(ev)
		})
		_ = resp.Body.Close()

		if err == nil {
			// 正常读到 EOF：回合完成。
			return sessionID, nil
		}
		if ctx.Err() != nil {
			return sessionID, ctx.Err()
		}
		if gotEvent {
			// 已收到事件后的断流：不重放（避免回合重复执行），透传错误。
			return sessionID, fmt.Errorf("ai-service SSE 流中断(已收到事件, 不自动重放): %w", err)
		}
		// 首事件前断流：退避重连。
		if attempts >= c.maxReconnects {
			return sessionID, fmt.Errorf("ai-service SSE 首事件前断流(重试 %d 次): %w", attempts, err)
		}
		attempts++
		if sleep := c.sleepBackoff(ctx, attempts); sleep {
			continue
		}
		return sessionID, ctx.Err()
	}
}

// sleepBackoff 按尝试次数指数退避；ctx 取消时返回 false。
func (c *AIServiceClient) sleepBackoff(ctx context.Context, attempt int) bool {
	d := retry.SaturatedBackoff(c.backoff, 8*time.Second, attempt)
	return retry.Wait(ctx, d) == nil
}

// parseSSE 按 text/event-stream 规范解析事件流。
//
// 支持字段：event / data（多行拼接）/ id / retry（保留）;注释行（":..."）
// 视为 keepalive 忽略。空行分发事件。返回是否至少分发过一条事件，
// 便于 ChatStream 的重连判定。
func parseSSE(r io.Reader, onEvent func(StreamEvent) error) (bool, error) {
	br := bufio.NewReaderSize(r, 64*1024)
	gotEvent := false
	var (
		eventName string
		dataLines []string
		eventID   string
	)
	dispatch := func() error {
		if eventName == "" && len(dataLines) == 0 {
			// 纯注释/空块。
			return nil
		}
		if eventName == "" {
			eventName = "message"
		}
		data := strings.Join(dataLines, "\n")
		gotEvent = true
		ev := StreamEvent{Event: eventName, ID: eventID}
		if strings.TrimSpace(data) != "" {
			ev.Data = json.RawMessage(data)
		}
		if err := onEvent(ev); err != nil {
			return err
		}
		return nil
	}
	reset := func() {
		eventName = ""
		dataLines = dataLines[:0]
		eventID = ""
	}
	for {
		line, err := br.ReadString('\n')
		if line == "" && err != nil {
			if err == io.EOF {
				break
			}
			return gotEvent, err
		}
		trimmed := strings.TrimRight(line, "\r\n")
		switch {
		case trimmed == "":
			if derr := dispatch(); derr != nil {
				return gotEvent, derr
			}
			reset()
		case strings.HasPrefix(trimmed, ":"):
			// keepalive 注释帧（ai-service ": keepalive"）——忽略。
		case strings.HasPrefix(trimmed, "event:"):
			eventName = strings.TrimSpace(strings.TrimPrefix(trimmed, "event:"))
		case strings.HasPrefix(trimmed, "id:"):
			eventID = strings.TrimSpace(strings.TrimPrefix(trimmed, "id:"))
		case strings.HasPrefix(trimmed, "retry:"):
			// 服务端建议的重连间隔——当前忽略（退避策略本地自管）。
		case strings.HasPrefix(trimmed, "data:"):
			dataLines = append(dataLines, strings.TrimPrefix(strings.TrimPrefix(trimmed, "data:"), " "))
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return gotEvent, err
		}
	}
	// EOF 时的尾块（无结尾空行）也分发，避免吞掉最后一条事件。
	if derr := dispatch(); derr != nil {
		return gotEvent, derr
	}
	return gotEvent, nil
}

// ---------- 会话域 ----------

// RemoteSession 远端会话摘要。
type RemoteSession struct {
	SessionID  string    `json:"session_id" yaml:"session_id"`
	Title      string    `json:"title" yaml:"title"`
	Summary    string    `json:"summary,omitempty" yaml:"summary,omitempty"`
	MessageCnt int       `json:"message_count,omitempty" yaml:"message_count,omitempty"`
	Pinned     bool      `json:"pinned,omitempty" yaml:"pinned,omitempty"`
	CreatedAt  time.Time `json:"created_at,omitempty" yaml:"created_at,omitempty"`
	UpdatedAt  time.Time `json:"updated_at,omitempty" yaml:"updated_at,omitempty"`
}

// ListSessions 拉取远端会话列表（GET /api/v2/ai/sessions）。
func (c *AIServiceClient) ListSessions(ctx context.Context, limit, offset int) ([]RemoteSession, error) {
	if limit <= 0 {
		limit = 30
	}
	req, err := c.newAIRequest(ctx, http.MethodGet,
		fmt.Sprintf("/api/v2/ai/sessions?limit=%d&offset=%d", limit, offset), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ai-service 会话列表请求失败: %w", err)
	}
	var out struct {
		Sessions []RemoteSession `json:"sessions" yaml:"sessions"`
	}
	if err := decodeEnvelope(resp, &out); err != nil {
		return nil, err
	}
	return out.Sessions, nil
}

// RemoteMessage 远端会话消息（对齐 ai-service session.Store 消息形态的只读子集）。
type RemoteMessage struct {
	Role    string          `json:"role" yaml:"role"`
	Content string          `json:"content,omitempty" yaml:"content,omitempty"`
	Parts   json.RawMessage `json:"parts,omitempty" yaml:"parts,omitempty"`
}

// GetSessionDetail 拉取远端会话详情与消息回放（GET /api/v2/ai/sessions/detail）。
func (c *AIServiceClient) GetSessionDetail(ctx context.Context, sessionID string) (*RemoteSession, []RemoteMessage, error) {
	if sessionID == "" {
		return nil, nil, fmt.Errorf("session_id 不能为空")
	}
	req, err := c.newAIRequest(ctx, http.MethodGet,
		"/api/v2/ai/sessions/detail?session_id="+urlQueryEscape(sessionID), nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("ai-service 会话详情请求失败: %w", err)
	}
	var out struct {
		Session  RemoteSession   `json:"session" yaml:"session"`
		Messages []RemoteMessage `json:"messages" yaml:"messages"`
	}
	if err := decodeEnvelope(resp, &out); err != nil {
		return nil, nil, err
	}
	return &out.Session, out.Messages, nil
}

// Cancel 取消进行中的远端回合（POST /api/v2/ai/chat/cancel）。
func (c *AIServiceClient) Cancel(ctx context.Context, sessionID string) error {
	if sessionID == "" {
		return fmt.Errorf("session_id 不能为空")
	}
	body, _ := json.Marshal(map[string]string{"session_id": sessionID})
	req, err := c.newAIRequest(ctx, http.MethodPost, "/api/v2/ai/chat/cancel", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("ai-service 取消请求失败: %w", err)
	}
	return decodeEnvelope(resp, nil)
}

// urlQueryEscape 的独立小包装，避免直接依赖 net/url 造成两处转义口径。
func urlQueryEscape(s string) string {
	// %x 编码即可满足 session_id 字符集（前缀 + 时间戳 + pid）。
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') ||
			ch == '-' || ch == '_' || ch == '.' || ch == '~' {
			b.WriteByte(ch)
		} else {
			b.WriteByte('%')
			b.WriteByte(hex[ch>>4])
			b.WriteByte(hex[ch&0x0F])
		}
	}
	return b.String()
}

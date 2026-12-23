package mode

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/tuxbuddy/ai-agent/internal/platform"
)

// Config 是 config.yaml 中 `mode` 段的形态（issue #3）：
//
//	mode:
//	  name: managed
//	  ai_service:
//	    base_url: "http://ai.internal:8080"
//	    token: "..."
//	    session_prefix: "aiagent-"
//	  manage:
//	    base_url: "http://manage.internal:8081"
//	    token: "..."
//
// 所有字段都可用环境变量覆盖（灰度不改配置文件）：
//
//	AI_AGENT_MODE            → Name
//	AI_SERVICE_BASE_URL      → AIService.BaseURL
//	AI_SERVICE_TOKEN         → AIService.Token
//	AI_SERVICE_SESSION_PREFIX→ AIService.SessionPrefix
//	MANAGE_SERVICE_BASE_URL  → Manage.BaseURL
//	MANAGE_SERVICE_TOKEN     → Manage.Token
type Config struct {
	// Name 模式名：local（默认）/ managed / hybrid。
	Name string `json:"name,omitempty" yaml:"name,omitempty"`

	// AIService ai-service 接入配置（managed 模式必填 base_url；token 为 JWT）。
	AIService AIServiceConfig `json:"ai_service,omitempty" yaml:"ai_service,omitempty"`

	// Manage manage-service 接入配置（managed/hybrid 的主机资产工具需要；
	// token 为 /api/v1/auth/login 颁发的 JWT 用户 token）。
	Manage ManageConfig `json:"manage,omitempty" yaml:"manage,omitempty"`
}

// AIServiceConfig ai-service（远端会话 + 服务端模型）接入配置。
type AIServiceConfig struct {
	// BaseURL 形如 https://ai.example.com；接口前缀 /api/v2/ai 由客户端补齐。
	BaseURL string `json:"base_url,omitempty" yaml:"base_url,omitempty"`
	// Token JWT；经 Authorization: Bearer 发送（对齐 ai-service JWTFilter 提取顺序
	// 中的 Authorization 头）。
	Token string `json:"token,omitempty" yaml:"token,omitempty"`
	// SessionPrefix 本地生成远端会话 ID 时使用的前缀（便于在 ai-service
	// 侧按来源区分会话）；空串表示不设前缀。
	SessionPrefix string `json:"session_prefix,omitempty" yaml:"session_prefix,omitempty"`
	// TimeoutSec 单请求（含 SSE 整条流）的默认超时秒数；<=0 用 DefaultTimeoutSec。
	TimeoutSec int `json:"timeout_sec,omitempty" yaml:"timeout_sec,omitempty"`
}

// ManageConfig manage-service（主机资产）接入配置。
type ManageConfig struct {
	// BaseURL 形如 https://manage.example.com；接口前缀 /api/v1 由客户端补齐。
	BaseURL string `json:"base_url,omitempty" yaml:"base_url,omitempty"`
	// Token JWT 用户 token（/api/v1/auth/login 颁发）。企业内网部署时由
	// 运维定期轮换；本客户端不做自动登录（避免在 agent 侧保管管理员口令）。
	Token string `json:"token,omitempty" yaml:"token,omitempty"`
	// TimeoutSec 单请求超时秒数；<=0 用 DefaultTimeoutSec。
	TimeoutSec int `json:"timeout_sec,omitempty" yaml:"timeout_sec,omitempty"`
}

// DefaultTimeoutSec 是远端客户端的默认请求超时（SSE 长流按整体上限计）。
const DefaultTimeoutSec = 300

// TimeoutDuration 返回生效的超时时长（<=0 时取 DefaultTimeoutSec）。
func TimeoutDuration(sec int) time.Duration {
	if sec <= 0 {
		return DefaultTimeoutSec * time.Second
	}
	return time.Duration(sec) * time.Second
}

// 环境变量名集中定义，便于文档与测试对齐。
// AI_ 前缀的变量经 platform.GetenvCompat 读取（平台前缀兼容层，
// GetenvCompat("AGENT_MODE") 即 AI_AGENT_MODE）；MANAGE_ 前缀的
// 变量按字面名读取（对齐 manage-service 命名习惯）。
const (
	EnvMode            = "AI_AGENT_MODE"
	EnvAIBaseURL       = "AI_SERVICE_BASE_URL"
	EnvAIToken         = "AI_SERVICE_TOKEN"
	EnvAISessionPrefix = "AI_SERVICE_SESSION_PREFIX"
	EnvManageBaseURL   = "MANAGE_SERVICE_BASE_URL"
	EnvManageToken     = "MANAGE_SERVICE_TOKEN"
)

// Resolved 是完成环境变量合并与校验后的生效配置。
type Resolved struct {
	Mode Mode

	AIService AIServiceConfig
	Manage    ManageConfig
}

// envOverride 返回环境变量值（trim 后非空才视为已设置）。
// AI_ 前缀走 platform.GetenvCompat；其余按字面名 os.LookupEnv。
func envOverride(key string) string {
	if strings.HasPrefix(key, platform.EnvPrefix+"_") {
		return strings.TrimSpace(platform.GetenvCompat(strings.TrimPrefix(key, platform.EnvPrefix+"_")))
	}
	v, _ := os.LookupEnv(key)
	return strings.TrimSpace(v)
}

// Resolve 把环境变量覆盖合并进配置并解析模式名。
// 环境变量优先于配置文件（灰度切换不用改文件，与 AI_USE_RUNTIME_LOOP 同策略）。
// 语法层非法（未知模式名）返回错误；跨字段校验（如 managed 必须配 ai_service）
// 由 Validate 负责，便于分层报错。
func (c *Config) Resolve() (*Resolved, error) {
	if c == nil {
		c = &Config{}
	}
	name := c.Name
	if v := envOverride(EnvMode); v != "" {
		name = v
	}
	m, err := ParseMode(name)
	if err != nil {
		return nil, err
	}

	r := &Resolved{Mode: m, AIService: c.AIService, Manage: c.Manage}

	if v := envOverride(EnvAIBaseURL); v != "" {
		r.AIService.BaseURL = v
	}
	if v := envOverride(EnvAIToken); v != "" {
		r.AIService.Token = v
	}
	if v := envOverride(EnvAISessionPrefix); v != "" {
		r.AIService.SessionPrefix = v
	}
	if v := envOverride(EnvManageBaseURL); v != "" {
		r.Manage.BaseURL = v
	}
	if v := envOverride(EnvManageToken); v != "" {
		r.Manage.Token = v
	}
	return r, nil
}

// Validate 校验生效配置的跨字段约束：
//
//   - managed：必须配置 ai_service.base_url（远端会话/模型是 managed 的定义本身）。
//   - managed/hybrid：注册主机资产工具需要 manage.base_url；缺失不视为致命
//     （工具不注册并给出告警），因此这里不报错，仅由 NeedsManage 返回提示。
func (r *Resolved) Validate() error {
	if r == nil {
		return fmt.Errorf("模式配置为空")
	}
	if !r.Mode.IsValid() {
		return fmt.Errorf("无效的运行模式 %q", r.Mode)
	}
	if r.Mode.UsesRemoteModel() && strings.TrimSpace(r.AIService.BaseURL) == "" {
		return fmt.Errorf("mode=managed 需要配置 mode.ai_service.base_url（或环境变量 %s）", EnvAIBaseURL)
	}
	if !strings.HasPrefix(strings.TrimSpace(r.AIService.BaseURL), "http") && r.AIService.BaseURL != "" {
		return fmt.Errorf("mode.ai_service.base_url 必须以 http(s) 开头，当前 %q", r.AIService.BaseURL)
	}
	if r.Manage.BaseURL != "" && !strings.HasPrefix(strings.TrimSpace(r.Manage.BaseURL), "http") {
		return fmt.Errorf("mode.manage.base_url 必须以 http(s) 开头，当前 %q", r.Manage.BaseURL)
	}
	return nil
}

// NeedsManage 报告该模式是否需要（但尚未配置）manage-service 接入。
// managed/hybrid 未配置 manage.base_url 时主机资产工具不可用——调用方
// 应告警而不是静默。
func (r *Resolved) NeedsManage() bool {
	return r.Mode.UsesHostAssets() && strings.TrimSpace(r.Manage.BaseURL) == ""
}

// NewSessionID 生成远端会话 ID：session_prefix + 短 UUID（若无 uuid 依赖则
// 用纳秒时间戳 + 随机数）。前缀为空时直接返回生成值。
// ai-service /api/v2/ai/chat 允许请求携带 session_id 复用会话；首回合不带
// session_id 时由服务端分配——这里显式生成以便本地镜像与断线重连归因。
func (r *Resolved) NewSessionID() string {
	id := newSessionID()
	if p := strings.TrimSpace(r.AIService.SessionPrefix); p != "" {
		return p + id
	}
	return id
}

// newSessionID 生成一端唯一性足够强的会话 ID（时间戳 + 进程内随机源）。
func newSessionID() string {
	return fmt.Sprintf("%d-%06d", time.Now().UnixNano(), os.Getpid()%1000000)
}

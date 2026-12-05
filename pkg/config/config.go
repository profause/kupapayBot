package config

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"github.com/spf13/viper"
)

type Environment string

const (
	ProductionEnvironment  Environment = "production"
	TestEnvironment        Environment = "test"
	StagingEnvironment     Environment = "staging"
	DevelopmentEnvironment Environment = "development"
	SandboxEnvironment     Environment = "sandbox"
)

// Config holds all configuration for the bot. The bot owns no financial state:
// it is a WhatsApp channel + conversation engine and tool server in front of
// the core KupaPay API.
type Config struct {
	App       AppConfig
	Database  DatabaseConfig
	Redis     RedisConfig
	Cache     CacheConfig
	Logger    LoggerConfig
	CORS      CORSConfig
	RateLimit RateLimitConfig
	WhatsApp  WhatsAppConfig
	OpenWA    OpenWAConfig
	MCP       MCPConfig
	CoreAPI   CoreAPIConfig `mapstructure:"coreapi"`
	AI        AIConfig
	Bot       BotConfig
}

type AppConfig struct {
	Name       string
	Env        Environment
	Port       int
	Host       string
	APIPrefix  string
	APIVersion string
	SecretKey  string
	BaseURL    string
}

func (c *AppConfig) Validate() error {
	if c.Name == "" {
		return fmt.Errorf("name must not be empty")
	}

	validEnvs := []Environment{ProductionEnvironment, TestEnvironment, StagingEnvironment, DevelopmentEnvironment, SandboxEnvironment}
	if !slices.Contains(validEnvs, c.Env) {
		return fmt.Errorf("environment variable %s is not valid", c.Env)
	}

	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535 (got %d)", c.Port)
	}

	if c.Host == "" {
		return fmt.Errorf("host must not be empty")
	}

	if c.APIPrefix != "" && c.APIPrefix[0] != '/' {
		return fmt.Errorf("APIPrefix must start with '/' (got %s)", c.APIPrefix)
	}

	return nil
}

func (c *AppConfig) IsProduction() bool { return c.Env == ProductionEnvironment }
func (c *AppConfig) IsSandbox() bool    { return c.Env == SandboxEnvironment }

// DatabaseConfig holds database configuration
type DatabaseConfig struct {
	WriteHost string
	ReadHost  string
	Port      int
	Name      string
	User      string
	Password  string
	SSLMode   string
}

func (c *DatabaseConfig) Validate() error {
	if c.ReadHost == "" && c.WriteHost != "" {
		c.ReadHost = c.WriteHost
	}
	if c.WriteHost == "" {
		return fmt.Errorf("WriteHost must not be empty (set DB_HOST)")
	}
	if c.ReadHost == "" {
		return fmt.Errorf("ReadHost must not be empty")
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535 (got %d)", c.Port)
	}
	if c.Name == "" {
		return fmt.Errorf("name (database name) must not be empty")
	}
	if c.User == "" {
		return fmt.Errorf("user must not be empty")
	}

	validSSLModes := []string{"disable", "require", "verify-ca", "verify-full"}
	if !slices.Contains(validSSLModes, c.SSLMode) {
		return fmt.Errorf("SSLMode must be one of: %v (got %s)", validSSLModes, c.SSLMode)
	}
	return nil
}

// RedisConfig holds Redis configuration
type RedisConfig struct {
	Host      string
	Port      int
	Username  string
	Password  string
	DB        int
	KeyPrefix string

	ClusterEnabled bool
	TLSEnabled     bool
	ClusterAddrs   []string

	SentinelEnabled    bool
	SentinelMasterName string
	SentinelAddrs      []string

	DialTimeout int
}

// RateLimitConfig configures the global pkg/ratelimit middleware.
type RateLimitConfig struct {
	Enabled      bool
	GlobalRate   int
	GlobalPeriod string
	KeyPrefix    string
}

// CacheConfig holds cache configuration
type CacheConfig struct {
	Type                string
	UseFallback         bool
	MemoryMaxSize       int
	MemoryMaxBytes      int64
	MemoryCleanupSec    int
	MemoryDefaultTTLSec int
}

// LoggerConfig holds logger configuration
type LoggerConfig struct {
	Level             string
	Format            string
	Output            string
	Caller            bool
	RotateEnabled     bool
	RotateMaxSizeMB   int
	RotateMaxAgeDays  int
	RotateMaxBackups  int
	RotateCompressLog bool
}

// CORSConfig holds CORS configuration
type CORSConfig struct {
	Origin      string
	Credentials bool
}

// WhatsAppConfig is the Meta Cloud API connection. AppSecret verifies inbound
// webhook signatures; AccessToken authorises outbound sends.
type WhatsAppConfig struct {
	BaseURL       string
	APIVersion    string
	PhoneNumberID string
	AccessToken   string
	AppSecret     string
	VerifyToken   string
	// SendTimeout bounds an outbound Graph API call, in seconds.
	SendTimeout int
	// StatusTemplate is the pre-approved template used for out-of-window
	// transfer status updates. Empty means text (in-window) is attempted.
	StatusTemplate   string
	TemplateLanguage string
}

func (c *WhatsAppConfig) Validate() error {
	if c.BaseURL == "" {
		return fmt.Errorf("whatsapp.baseurl must not be empty")
	}
	if c.APIVersion == "" {
		return fmt.Errorf("whatsapp.apiversion must not be empty")
	}
	return nil
}

// Enabled reports whether the WhatsApp credentials are present. When they are
// not, the channel still boots so /health and local development work, but
// outbound sends fail loudly instead of silently doing nothing.
func (c *WhatsAppConfig) Enabled() bool {
	return strings.TrimSpace(c.AccessToken) != "" && strings.TrimSpace(c.PhoneNumberID) != ""
}

// OpenWAConfig configures webhook verification for OpenWA event deliveries.
type OpenWAConfig struct {
	WebhookSecret string
}

// MCPConfig configures access to the remote MCP tools endpoint.
type MCPConfig struct {
	APIKey string
}

// CoreAPIConfig points at the separate KupaPay API that owns fx, offers,
// transfers, payments and the ledger.
type CoreAPIConfig struct {
	BaseURL       string
	APIKey        string
	WebhookSecret string
	Timeout       int
	MaxRetries    int
	RetryBackoff  int
}

func (c *CoreAPIConfig) Validate() error {
	if strings.TrimSpace(c.BaseURL) == "" {
		return fmt.Errorf("coreapi.baseurl must not be empty")
	}
	if c.Timeout < 1 {
		return fmt.Errorf("coreapi.timeout must be positive")
	}
	return nil
}

// AIConfig configures the intent resolver. The model only classifies; it never
// computes money and never executes a transfer.
type AIConfig struct {
	BaseURL         string
	APIKey          string
	Model           string
	Timeout         int
	MinConfidence   float64
	MaxOutputTokens int
}

// BotConfig holds conversation-engine tuning.
type BotConfig struct {
	// SessionTTL is how long an idle conversation keeps its slots, in minutes.
	SessionTTL int
	// WorkerConcurrency is the number of jobs processed in parallel.
	WorkerConcurrency int
	// WorkerPollInterval is the job-queue poll cadence, in milliseconds.
	WorkerPollInterval int
	// MaxMessageAge is the oldest inbound message the bot will process, in
	// seconds. Meta retries old webhooks; stale replies are worse than none.
	MaxMessageAge int
}

type Service interface {
	Get() *Config
	Load() error
}

type service struct {
	config *Config
}

func NewService() Service {
	return &service{}
}

// Load loads configuration from .env and environment variables.
func (s *service) Load() error {
	_ = godotenv.Overload()

	v := viper.New()
	s.setDefaults(v)

	v.AutomaticEnv()
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))

	bindings := [][3]string{
		// app
		{"app.name", "APP_NAME", ""},
		{"app.env", "APP_ENV", ""},
		{"app.port", "APP_PORT", "PORT"},
		{"app.host", "APP_HOST", ""},
		{"app.apiprefix", "APP_APIPREFIX", ""},
		{"app.apiversion", "APP_APIVERSION", ""},
		{"app.secretkey", "APP_SECRET_KEY", "APP_SECRETKEY"},
		{"app.baseurl", "APP_BASE_URL", ""},

		// database
		{"database.host", "DB_HOST", ""},
		{"database.writehost", "DB_WRITE_HOST", ""},
		{"database.readhost", "DB_READ_HOST", ""},
		{"database.port", "DB_PORT", ""},
		{"database.name", "DB_NAME", ""},
		{"database.user", "DB_USER", ""},
		{"database.password", "DB_PASSWORD", ""},
		{"database.sslmode", "DB_SSL_MODE", "DB_SSLMODE"},

		// redis
		{"redis.host", "REDIS_HOST", ""},
		{"redis.port", "REDIS_PORT", ""},
		{"redis.username", "REDIS_USERNAME", ""},
		{"redis.password", "REDIS_PASSWORD", ""},
		{"redis.db", "REDIS_DB", ""},
		{"redis.keyprefix", "REDIS_KEY_PREFIX", ""},
		{"redis.clusterenabled", "REDIS_CLUSTER_ENABLED", ""},
		{"redis.tlsenabled", "REDIS_TLS_ENABLED", ""},
		{"redis.clusteraddrs", "REDIS_CLUSTER_ADDRS", ""},
		{"redis.sentinelenabled", "REDIS_SENTINEL_ENABLED", ""},
		{"redis.sentinelmastername", "REDIS_SENTINEL_MASTER_NAME", ""},
		{"redis.sentineladdrs", "REDIS_SENTINEL_ADDRS", ""},
		{"redis.dialtimeout", "REDIS_DIAL_TIMEOUT", ""},

		// cache
		{"cache.type", "CACHE_TYPE", ""},
		{"cache.usefallback", "CACHE_USE_FALLBACK", ""},
		{"cache.memorymaxsize", "CACHE_MEMORY_MAX_SIZE", ""},
		{"cache.memorymaxbytes", "CACHE_MEMORY_MAX_BYTES", ""},
		{"cache.memorycleanupsec", "CACHE_MEMORY_CLEANUP_SEC", ""},
		{"cache.memorydefaultttlsec", "CACHE_MEMORY_DEFAULT_TTL_SEC", ""},

		// logger
		{"logger.level", "LOGGER_LEVEL", ""},
		{"logger.format", "LOGGER_FORMAT", ""},
		{"logger.output", "LOGGER_OUTPUT", ""},
		{"logger.caller", "LOGGER_CALLER", ""},
		{"logger.rotateenabled", "LOGGER_ROTATE_ENABLED", ""},
		{"logger.rotatemaxsizemb", "LOGGER_ROTATE_MAX_SIZE_MB", ""},
		{"logger.rotatemaxagedays", "LOGGER_ROTATE_MAX_AGE_DAYS", ""},
		{"logger.rotatemaxbackups", "LOGGER_ROTATE_MAX_BACKUPS", ""},
		{"logger.rotatecompresslog", "LOGGER_ROTATE_COMPRESS", ""},

		// cors
		{"cors.origin", "CORS_ORIGIN", ""},
		{"cors.credentials", "CORS_CREDENTIALS", ""},

		// rate limit
		{"ratelimit.enabled", "RATE_LIMIT_ENABLED", ""},
		{"ratelimit.globalrate", "RATE_LIMIT_GLOBAL_RATE", ""},
		{"ratelimit.globalperiod", "RATE_LIMIT_GLOBAL_PERIOD", ""},
		{"ratelimit.keyprefix", "RATE_LIMIT_KEY_PREFIX", ""},

		// whatsapp
		{"whatsapp.baseurl", "WHATSAPP_BASE_URL", ""},
		{"whatsapp.apiversion", "WHATSAPP_API_VERSION", ""},
		{"whatsapp.phonenumberid", "WHATSAPP_PHONE_NUMBER_ID", ""},
		{"whatsapp.accesstoken", "WHATSAPP_ACCESS_TOKEN", ""},
		{"whatsapp.appsecret", "WHATSAPP_APP_SECRET", ""},
		{"whatsapp.verifytoken", "WHATSAPP_VERIFY_TOKEN", ""},
		{"whatsapp.sendtimeout", "WHATSAPP_SEND_TIMEOUT", ""},
		{"whatsapp.statustemplate", "WHATSAPP_STATUS_TEMPLATE", ""},
		{"whatsapp.templatelanguage", "WHATSAPP_TEMPLATE_LANGUAGE", ""},

		// OpenWA
		{"openwa.webhooksecret", "OPENWA_WEBHOOK_SECRET", ""},

		// MCP
		{"mcp.apikey", "MCP_API_KEY", ""},

		// core api
		{"coreapi.baseurl", "CORE_API_BASE_URL", ""},
		{"coreapi.apikey", "CORE_API_KEY", ""},
		{"coreapi.webhooksecret", "CORE_API_WEBHOOK_SECRET", ""},
		{"coreapi.timeout", "CORE_API_TIMEOUT", ""},
		{"coreapi.maxretries", "CORE_API_MAX_RETRIES", ""},
		{"coreapi.retrybackoff", "CORE_API_RETRY_BACKOFF", ""},

		// ai
		{"ai.baseurl", "OPENAI_BASE_URL", ""},
		{"ai.apikey", "OPENAI_API_KEY", ""},
		{"ai.model", "OPENAI_MODEL", ""},
		{"ai.timeout", "OPENAI_TIMEOUT", ""},
		{"ai.minconfidence", "AI_MIN_CONFIDENCE", ""},
		{"ai.maxoutputtokens", "AI_MAX_OUTPUT_TOKENS", ""},

		// bot
		{"bot.sessionttl", "BOT_SESSION_TTL_MINUTES", ""},
		{"bot.workerconcurrency", "BOT_WORKER_CONCURRENCY", ""},
		{"bot.workerpollinterval", "BOT_WORKER_POLL_INTERVAL_MS", ""},
		{"bot.maxmessageage", "BOT_MAX_MESSAGE_AGE_SECONDS", ""},
	}
	for _, b := range bindings {
		envs := []string{b[1]}
		if b[2] != "" {
			envs = append(envs, b[2])
		}
		if err := v.BindEnv(append([]string{b[0]}, envs...)...); err != nil {
			return fmt.Errorf("error binding %s env var: %w", b[0], err)
		}
	}

	s.config = &Config{}
	if err := v.Unmarshal(s.config); err != nil {
		return fmt.Errorf("error unmarshaling config: %w", err)
	}

	// DB_WRITE_HOST/DB_READ_HOST are optional; DB_HOST is the common case.
	if s.config.Database.WriteHost == "" {
		s.config.Database.WriteHost = v.GetString("database.host")
	}
	if s.config.Database.ReadHost == "" {
		s.config.Database.ReadHost = s.config.Database.WriteHost
	}

	if addrs := splitCSV(v.GetString("redis.clusteraddrs")); len(addrs) > 0 {
		s.config.Redis.ClusterAddrs = addrs
	}
	if addrs := splitCSV(v.GetString("redis.sentineladdrs")); len(addrs) > 0 {
		s.config.Redis.SentinelAddrs = addrs
	}

	if err := s.config.App.Validate(); err != nil {
		return fmt.Errorf("invalid app config: %w", err)
	}
	if err := s.config.Database.Validate(); err != nil {
		return fmt.Errorf("invalid database config: %w", err)
	}
	if err := s.config.WhatsApp.Validate(); err != nil {
		return fmt.Errorf("invalid whatsapp config: %w", err)
	}
	if err := s.config.CoreAPI.Validate(); err != nil {
		return fmt.Errorf("invalid core api config: %w", err)
	}
	return nil
}

func splitCSV(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func (s *service) setDefaults(v *viper.Viper) {
	v.SetDefault("app.name", "kupapaybot")
	v.SetDefault("app.env", DevelopmentEnvironment)
	v.SetDefault("app.port", 3000)
	v.SetDefault("app.host", "0.0.0.0")
	v.SetDefault("app.apiprefix", "/api")
	v.SetDefault("app.apiversion", "v1")
	v.SetDefault("app.secretkey", "")
	v.SetDefault("app.baseurl", "")

	v.SetDefault("database.host", "localhost")
	v.SetDefault("database.writehost", "")
	v.SetDefault("database.readhost", "")
	v.SetDefault("database.port", 5432)
	v.SetDefault("database.name", "kupapaybot")
	v.SetDefault("database.user", "postgres")
	v.SetDefault("database.password", "")
	v.SetDefault("database.sslmode", "disable")

	v.SetDefault("redis.host", "localhost")
	v.SetDefault("redis.port", 6379)
	v.SetDefault("redis.db", 0)
	v.SetDefault("redis.keyprefix", "")
	v.SetDefault("redis.clusterenabled", false)
	v.SetDefault("redis.tlsenabled", false)
	v.SetDefault("redis.clusteraddrs", []string{})
	v.SetDefault("redis.sentinelenabled", false)
	v.SetDefault("redis.sentinelmastername", "mymaster")
	v.SetDefault("redis.sentineladdrs", []string{})
	v.SetDefault("redis.dialtimeout", 10)

	v.SetDefault("cache.type", "hybrid")
	v.SetDefault("cache.usefallback", true)
	v.SetDefault("cache.memorymaxsize", 1000)
	v.SetDefault("cache.memorymaxbytes", 100*1024*1024)
	v.SetDefault("cache.memorycleanupsec", 60)
	v.SetDefault("cache.memorydefaultttlsec", 300)

	v.SetDefault("logger.level", "info")
	v.SetDefault("logger.format", "json")
	v.SetDefault("logger.output", "stdout")
	v.SetDefault("logger.caller", false)
	v.SetDefault("logger.rotateenabled", false)
	v.SetDefault("logger.rotatemaxsizemb", 100)
	v.SetDefault("logger.rotatemaxagedays", 30)
	v.SetDefault("logger.rotatemaxbackups", 3)
	v.SetDefault("logger.rotatecompresslog", false)

	v.SetDefault("cors.origin", "*")
	v.SetDefault("cors.credentials", false)

	v.SetDefault("ratelimit.enabled", true)
	v.SetDefault("ratelimit.globalrate", 300)
	v.SetDefault("ratelimit.globalperiod", "1m")
	v.SetDefault("ratelimit.keyprefix", "")

	v.SetDefault("whatsapp.baseurl", "https://graph.facebook.com")
	v.SetDefault("whatsapp.apiversion", "v22.0")
	v.SetDefault("whatsapp.phonenumberid", "")
	v.SetDefault("whatsapp.accesstoken", "")
	v.SetDefault("whatsapp.appsecret", "")
	v.SetDefault("whatsapp.verifytoken", "")
	v.SetDefault("whatsapp.sendtimeout", 10)
	v.SetDefault("whatsapp.statustemplate", "")
	v.SetDefault("whatsapp.templatelanguage", "en")

	v.SetDefault("openwa.webhooksecret", "")

	v.SetDefault("mcp.apikey", "")

	v.SetDefault("coreapi.baseurl", "http://localhost:3001")
	v.SetDefault("coreapi.apikey", "")
	v.SetDefault("coreapi.webhooksecret", "")
	v.SetDefault("coreapi.timeout", 3)
	v.SetDefault("coreapi.maxretries", 1)
	v.SetDefault("coreapi.retrybackoff", 200)

	v.SetDefault("ai.baseurl", "https://api.openai.com/v1")
	v.SetDefault("ai.apikey", "")
	v.SetDefault("ai.model", "gpt-4.1-mini")
	v.SetDefault("ai.timeout", 5)
	v.SetDefault("ai.minconfidence", 0.75)
	v.SetDefault("ai.maxoutputtokens", 400)

	v.SetDefault("bot.sessionttl", 30)
	v.SetDefault("bot.workerconcurrency", 4)
	v.SetDefault("bot.workerpollinterval", 500)
	v.SetDefault("bot.maxmessageage", 300)
}

func (s *service) Get() *Config { return s.config }

func (s *service) SessionTTL() time.Duration {
	return time.Duration(s.config.Bot.SessionTTL) * time.Minute
}

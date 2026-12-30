package config_test

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/HumanInitiative/agent-harness-go/internal/platform/config"
)

var validKey = strings.Repeat("k", 64)

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func requiredOnly() map[string]string {
	return map[string]string{"GEMINI_API_KEY": "gemini-secret", "API_KEYS": validKey}
}

func TestLoadFrom_AppliesDefaults(t *testing.T) {
	cfg, err := config.LoadFrom(env(requiredOnly()))
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}

	checks := map[string]bool{
		"HTTPAddr":         cfg.HTTPAddr == ":8080",
		"RequestTimeout":   cfg.RequestTimeout == 60*time.Second,
		"ShutdownTimeout":  cfg.ShutdownTimeout == 70*time.Second,
		"SwaggerEnabled":   !cfg.SwaggerEnabled,
		"LogLevel":         cfg.LogLevel == slog.LevelInfo,
		"LogFormat":        cfg.LogFormat == "json",
		"MaxToolTurns":     cfg.MaxToolTurns == 4,
		"HistoryWindow":    cfg.HistoryWindow == 20,
		"ConversationTTL":  cfg.ConversationTTL == 24*time.Hour,
		"RateLimit":        cfg.RateLimitPerMinute == 30 && cfg.RateLimitBurst == 10,
		"MaxRequestBytes":  cfg.MaxRequestBytes == 64*1024,
		"SystemPrompt set": cfg.SystemPrompt != "",
	}
	for name, ok := range checks {
		if !ok {
			t.Errorf("default for %s not applied: %+v", name, cfg)
		}
	}
}

func TestLoadFrom_ParsesOverrides(t *testing.T) {
	vars := requiredOnly()
	vars["API_KEYS"] = validKey + " , " + strings.Repeat("z", 40)
	vars["LOG_LEVEL"] = "debug"
	vars["LOG_FORMAT"] = "TEXT"
	vars["SWAGGER_ENABLED"] = "true"
	vars["HISTORY_WINDOW_MESSAGES"] = "0"

	cfg, err := config.LoadFrom(env(vars))
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if len(cfg.APIKeys) != 2 || cfg.APIKeys[0] != validKey {
		t.Errorf("API_KEYS not split and trimmed: %q", cfg.APIKeys)
	}
	if cfg.LogLevel != slog.LevelDebug || cfg.LogFormat != "text" || !cfg.SwaggerEnabled || cfg.HistoryWindow != 0 {
		t.Errorf("overrides not applied: %+v", cfg)
	}
}

func TestLoadFrom_FallsBackToGoogleAPIKey(t *testing.T) {
	cfg, err := config.LoadFrom(env(map[string]string{"GOOGLE_API_KEY": "g", "API_KEYS": validKey}))
	if err != nil || cfg.GeminiAPIKey != "g" {
		t.Fatalf("expected GOOGLE_API_KEY fallback, got %q, %v", cfg.GeminiAPIKey, err)
	}
}

func TestLoadFrom_RejectsInvalidConfiguration(t *testing.T) {
	cases := map[string]map[string]string{
		"missing gemini key": {"API_KEYS": validKey},
		"missing api keys":   {"GEMINI_API_KEY": "g"},
		"short api key":      {"GEMINI_API_KEY": "g", "API_KEYS": "short"},
		"non-numeric int":    merge(requiredOnly(), "MAX_TOOL_TURNS", "four"),
		"zero tool turns":    merge(requiredOnly(), "MAX_TOOL_TURNS", "0"),
		"negative history":   merge(requiredOnly(), "HISTORY_WINDOW_MESSAGES", "-1"),
		"bad log level":      merge(requiredOnly(), "LOG_LEVEL", "verbose"),
		"bad log format":     merge(requiredOnly(), "LOG_FORMAT", "xml"),
		"bad bool":           merge(requiredOnly(), "SWAGGER_ENABLED", "yes please"),
		"shutdown shorter than request": merge(merge(requiredOnly(),
			"REQUEST_TIMEOUT_SECONDS", "60"), "SHUTDOWN_TIMEOUT_SECONDS", "30"),
	}
	for name, vars := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := config.LoadFrom(env(vars)); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestLoadFrom_ReportsEveryProblemAtOnce(t *testing.T) {
	_, err := config.LoadFrom(env(map[string]string{"MAX_TOOL_TURNS": "x", "LOG_FORMAT": "xml"}))
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"GEMINI_API_KEY", "API_KEYS", "MAX_TOOL_TURNS", "LOG_FORMAT"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %s: %v", want, err)
		}
	}
}

func TestConfig_LogValueNeverContainsSecrets(t *testing.T) {
	cfg, err := config.LoadFrom(env(requiredOnly()))
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	rendered := cfg.LogValue().String()
	for _, secret := range []string{validKey, "gemini-secret"} {
		if strings.Contains(rendered, secret) {
			t.Fatalf("secret leaked into log value: %s", rendered)
		}
	}
}

func TestLoadFrom_RedisIsOffByDefault(t *testing.T) {
	cfg, err := config.LoadFrom(env(requiredOnly()))
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if cfg.RedisURL != "" || cfg.RedisKeyPrefix != "harness:" {
		t.Errorf("redis defaults = %q, %q", cfg.RedisURL, cfg.RedisKeyPrefix)
	}
}

func TestLoadFrom_ValidatesRedisURLWithoutEchoingIt(t *testing.T) {
	for _, ok := range []string{"redis://cache:6379/0", "rediss://:pw@cache.example.org:6380"} {
		if _, err := config.LoadFrom(env(merge(requiredOnly(), "REDIS_URL", ok))); err != nil {
			t.Errorf("REDIS_URL=%q rejected: %v", ok, err)
		}
	}
	for _, bad := range []string{"cache:6379", "http://:s3cret@cache", "redis://", "://x"} {
		_, err := config.LoadFrom(env(merge(requiredOnly(), "REDIS_URL", bad)))
		if err == nil {
			t.Errorf("REDIS_URL=%q accepted", bad)
			continue
		}
		if strings.Contains(err.Error(), "s3cret") {
			t.Errorf("error leaks the password: %v", err)
		}
	}
}

func TestConfig_LogValueHidesTheRedisURL(t *testing.T) {
	cfg, err := config.LoadFrom(env(merge(requiredOnly(), "REDIS_URL", "redis://:s3cret@cache:6379")))
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	rendered := cfg.LogValue().String()
	if strings.Contains(rendered, "s3cret") || !strings.Contains(rendered, "redis_enabled=true") {
		t.Errorf("log value = %s", rendered)
	}
}

func merge(base map[string]string, key, value string) map[string]string {
	out := make(map[string]string, len(base)+1)
	for k, v := range base {
		out[k] = v
	}
	out[key] = value
	return out
}

func TestLoadFrom_WebToolsDisabledByDefaultAndNotValidated(t *testing.T) {
	vars := requiredOnly()
	vars["WEB_SEARCH_PROVIDERS"] = "bogus" // ignored while the feature is off
	cfg, err := config.LoadFrom(env(vars))
	if err != nil {
		t.Fatalf("disabled web tools must not be validated: %v", err)
	}
	if cfg.Web.Enabled {
		t.Fatal("web tools must default to disabled")
	}
}

func TestLoadFrom_WebToolsDefaults(t *testing.T) {
	vars := merge(requiredOnly(), "WEB_TOOLS_ENABLED", "true")
	cfg, err := config.LoadFrom(env(vars))
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	w := cfg.Web
	if strings.Join(w.Providers, ",") != "duckduckgo" || !w.RespectRobotsOnFetch || w.DomainRatePerSecond != 1 ||
		w.FetchTimeout != 15*time.Second || w.SearchLanguage != "id" || !strings.Contains(w.UserAgent, "https://") {
		t.Fatalf("unexpected defaults: %+v", w)
	}

	withSearx := merge(vars, "SEARXNG_URL", "http://searxng:8080")
	cfg, err = config.LoadFrom(env(withSearx))
	if err != nil || strings.Join(cfg.Web.Providers, ",") != "searxng,duckduckgo" {
		t.Fatalf("with SEARXNG_URL, searxng should come first: %v, %v", cfg.Web.Providers, err)
	}
}

func TestLoadFrom_RejectsInvalidWebConfig(t *testing.T) {
	on := merge(requiredOnly(), "WEB_TOOLS_ENABLED", "true")
	cases := map[string]map[string]string{
		"unknown provider":           merge(on, "WEB_SEARCH_PROVIDERS", "google"),
		"duplicate provider":         merge(on, "WEB_SEARCH_PROVIDERS", "duckduckgo,duckduckgo"),
		"searxng without url":        merge(on, "WEB_SEARCH_PROVIDERS", "searxng"),
		"user agent without contact": merge(on, "WEB_USER_AGENT", "MyBot/1.0"),
		"fetch timeout too long":     merge(on, "WEB_FETCH_TIMEOUT_SECONDS", "60"),
		"bad rate":                   merge(on, "WEB_DOMAIN_REQUESTS_PER_SECOND", "-1"),
	}
	for name, vars := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := config.LoadFrom(env(vars)); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestLoadFrom_FractionalDomainRate(t *testing.T) {
	cfg, err := config.LoadFrom(env(merge(merge(requiredOnly(), "WEB_TOOLS_ENABLED", "true"), "WEB_DOMAIN_REQUESTS_PER_SECOND", "0.5")))
	if err != nil || cfg.Web.DomainRatePerSecond != 0.5 {
		t.Fatalf("got %v, %v", cfg.Web.DomainRatePerSecond, err)
	}
}

func TestLoadFrom_CSRToolsOffByDefault(t *testing.T) {
	cfg, err := config.LoadFrom(env(requiredOnly()))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CSR.ToolsEnabled || cfg.CSR.DBPath != "data/csr.db" || cfg.CSR.InstitutionProfilePath != "config/institution-profile.yaml" {
		t.Fatalf("unexpected CSR defaults: %+v", cfg.CSR)
	}
	if _, err := config.LoadFrom(env(merge(merge(requiredOnly(), "CSR_TOOLS_ENABLED", "true"), "CSR_DB_PATH", " "))); err != nil {
		// A blank value falls back to the default path, which is fine.
		t.Fatalf("blank path should fall back to the default: %v", err)
	}
}

func TestLoadFrom_OnDemandNeedsWebToolsAndAShortTimeout(t *testing.T) {
	base := merge(merge(requiredOnly(), "CSR_TOOLS_ENABLED", "true"), "CSR_ON_DEMAND_ENABLED", "true")
	if _, err := config.LoadFrom(env(base)); err == nil || !strings.Contains(err.Error(), "WEB_TOOLS_ENABLED") {
		t.Fatalf("on-demand lookups need the web tools: %v", err)
	}
	withWeb := merge(base, "WEB_TOOLS_ENABLED", "true")
	cfg, err := config.LoadFrom(env(withWeb))
	if err != nil || !cfg.CSR.OnDemandEnabled || cfg.CSR.OnDemandTimeout != 40*time.Second || cfg.CSR.OnDemandPerHour != 20 {
		t.Fatalf("got %+v, %v", cfg.CSR, err)
	}
	if _, err := config.LoadFrom(env(merge(withWeb, "CSR_ON_DEMAND_TIMEOUT_SECONDS", "60"))); err == nil ||
		!strings.Contains(err.Error(), "CSR_ON_DEMAND_TIMEOUT_SECONDS") {
		t.Fatalf("a lookup must leave the model time to answer: %v", err)
	}
}

func TestLoadFrom_ReviewerKeyIDsMustBeFingerprints(t *testing.T) {
	cfg, err := config.LoadFrom(env(merge(requiredOnly(), "CSR_REVIEWER_KEY_IDS", "0123456789ab, a1b2c3d4e5f6")))
	if err != nil || len(cfg.CSR.ReviewerKeyIDs) != 2 {
		t.Fatalf("got %v, %v", cfg.CSR.ReviewerKeyIDs, err)
	}
	if _, err := config.LoadFrom(env(merge(requiredOnly(), "CSR_REVIEWER_KEY_IDS", validKey))); err == nil ||
		!strings.Contains(err.Error(), "never put the key itself here") {
		t.Fatalf("a raw key must be refused: %v", err)
	}
}

func TestLoadCrawlerFrom_NeedsNoAPIKeysAndForcesWebValidation(t *testing.T) {
	cfg, err := config.LoadCrawlerFrom(env(map[string]string{}))
	if err != nil {
		t.Fatalf("a discovery-only crawler needs no secrets: %v", err)
	}
	if !cfg.Web.Enabled || cfg.Workers != 4 || cfg.CompaniesPerRun != 100 || cfg.MaxRunDuration != 3*time.Hour || cfg.GeminiAPIKey != "" {
		t.Fatalf("unexpected crawler defaults: %+v", cfg)
	}
	// Web settings are validated even though WEB_TOOLS_ENABLED is unset.
	if _, err := config.LoadCrawlerFrom(env(map[string]string{"WEB_USER_AGENT": "NoContactBot"})); err == nil {
		t.Fatal("crawler must reject a User-Agent without contact details")
	}
	if _, err := config.LoadCrawlerFrom(env(map[string]string{"CSR_CRAWL_WORKERS": "0"})); err == nil {
		t.Fatal("zero workers must be rejected")
	}
}

func TestLoad_ReportDocsDir(t *testing.T) {
	cfg, err := config.LoadFrom(env(requiredOnly()))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Report.ToolsEnabled || cfg.Report.DocsDir != "data/report-docs" {
		t.Errorf("defaults: %+v", cfg.Report)
	}
	cfg, err = config.LoadFrom(env(merge(merge(requiredOnly(), "REPORT_TOOLS_ENABLED", "true"), "REPORT_DOCS_DIR", "/srv/docs")))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Report.ToolsEnabled || cfg.Report.DocsDir != "/srv/docs" {
		t.Errorf("enabled: %+v", cfg.Report)
	}
}

func TestLoad_ReportAPI(t *testing.T) {
	on := merge(requiredOnly(), "REPORT_TOOLS_ENABLED", "true")
	cfg, err := config.LoadFrom(env(merge(merge(merge(on, "REPORT_API_URL", "https://donations.example.org/"), "REPORT_API_KEY", "k"), "REPORT_API_TIMEOUT_SECONDS", "20")))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Report.APIURL != "https://donations.example.org" || cfg.Report.APIKey != "k" || cfg.Report.APITimeout != 20*time.Second {
		t.Errorf("report API: %+v", cfg.Report)
	}
	for name, vars := range map[string]map[string]string{
		"not a URL":        merge(on, "REPORT_API_URL", "donations.example.org"),
		"wrong scheme":     merge(on, "REPORT_API_URL", "ftp://donations.example.org"),
		"feature off":      merge(requiredOnly(), "REPORT_API_URL", "https://donations.example.org"),
		"timeout too long": merge(merge(on, "REPORT_API_URL", "https://d.example.org"), "REPORT_API_TIMEOUT_SECONDS", "60"),
	} {
		if _, err := config.LoadFrom(env(vars)); err == nil || !strings.Contains(err.Error(), "REPORT_API") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestConfig_LogValueHidesTheReportAPIKey(t *testing.T) {
	cfg, err := config.LoadFrom(env(merge(merge(merge(requiredOnly(), "REPORT_TOOLS_ENABLED", "true"),
		"REPORT_API_URL", "https://d.example.org"), "REPORT_API_KEY", "donation-api-secret")))
	if err != nil {
		t.Fatal(err)
	}
	rendered := cfg.LogValue().String()
	if strings.Contains(rendered, "donation-api-secret") {
		t.Fatalf("report API key leaked into log value: %s", rendered)
	}
	if !strings.Contains(rendered, "https://d.example.org") {
		t.Errorf("the API URL is not secret and should be logged: %s", rendered)
	}
}

func TestLoad_Outreach(t *testing.T) {
	cfg, err := config.LoadFrom(env(requiredOnly()))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Outreach.Enabled || cfg.Outreach.InputRupiahPerMillion != 0 {
		t.Errorf("defaults: %+v", cfg.Outreach)
	}
	on := merge(merge(requiredOnly(), "OUTREACH_ENABLED", "true"), "CSR_TOOLS_ENABLED", "true")
	cfg, err = config.LoadFrom(env(merge(merge(on, "MODEL_INPUT_RUPIAH_PER_MILLION_TOKENS", "1500"), "MODEL_OUTPUT_RUPIAH_PER_MILLION_TOKENS", "9000.5")))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Outreach.Enabled || cfg.Outreach.InputRupiahPerMillion != 1500 || cfg.Outreach.OutputRupiahPerMillion != 9000.5 {
		t.Errorf("outreach: %+v", cfg.Outreach)
	}
	if _, err := config.LoadFrom(env(merge(requiredOnly(), "OUTREACH_ENABLED", "true"))); err == nil || !strings.Contains(err.Error(), "CSR_TOOLS_ENABLED") {
		t.Errorf("outreach without the CSR index must fail, got %v", err)
	}
	for _, bad := range []string{"-1", "abc"} {
		if _, err := config.LoadFrom(env(merge(requiredOnly(), "MODEL_INPUT_RUPIAH_PER_MILLION_TOKENS", bad))); err == nil {
			t.Errorf("price %q must be refused", bad)
		}
	}
}

func TestLoad_OutreachProgramsFile(t *testing.T) {
	on := merge(merge(requiredOnly(), "OUTREACH_ENABLED", "true"), "CSR_TOOLS_ENABLED", "true")
	cfg, err := config.LoadFrom(env(merge(on, "OUTREACH_PROGRAMS_FILE", "config/hi-programs.yaml")))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Outreach.ProgramsFile != "config/hi-programs.yaml" {
		t.Errorf("ProgramsFile = %q", cfg.Outreach.ProgramsFile)
	}
	if cfg, err := config.LoadFrom(env(on)); err != nil || cfg.Outreach.ProgramsFile != "" {
		t.Errorf("no catalog by default: %+v %v", cfg.Outreach, err)
	}
	if _, err := config.LoadFrom(env(merge(requiredOnly(), "OUTREACH_PROGRAMS_FILE", "x.yaml"))); err == nil || !strings.Contains(err.Error(), "OUTREACH_PROGRAMS_FILE") {
		t.Errorf("a catalog file without the feature on must fail, got %v", err)
	}
}

func TestLoadFrom_SecurityAndMultiAgentHardening(t *testing.T) {
	vars := requiredOnly()
	vars["API_KEY_SCOPES"] = "0123456789ab=chat|reports, a1b2c3d4e5f6=csr:review"
	vars["TRUSTED_PROXY_CIDRS"] = "10.0.0.0/8, 172.16.0.0/12"
	vars["GENKIT_ROUTER_MODEL"] = "googleai/gemini-flash-lite"
	vars["GENKIT_EXTRACTOR_MODEL"] = "googleai/gemini-flash-extract"
	vars["MAX_TOOL_CALLS_PER_TURN"] = "6"
	vars["MAX_TOTAL_TOOL_CALLS"] = "15"
	vars["UNAUTH_RATE_LIMIT_PER_MINUTE"] = "30"
	vars["UNAUTH_RATE_LIMIT_BURST"] = "5"
	vars["MULTI_AGENT_ENABLED"] = "false"

	cfg, err := config.LoadFrom(env(vars))
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if len(cfg.APIKeyScopes["0123456789ab"]) != 2 || cfg.APIKeyScopes["a1b2c3d4e5f6"][0] != "csr:review" {
		t.Errorf("APIKeyScopes = %+v", cfg.APIKeyScopes)
	}
	if len(cfg.TrustedProxyCIDRs) != 2 || cfg.MultiAgentEnabled || cfg.MaxToolCallsPerTurn != 6 || cfg.MaxTotalToolCalls != 15 {
		t.Errorf("unexpected hardening config: %+v", cfg)
	}
	if cfg.GenkitRouterModel != "googleai/gemini-flash-lite" || cfg.GenkitExtractorModel != "googleai/gemini-flash-extract" {
		t.Errorf("unexpected model overrides: router=%q extractor=%q", cfg.GenkitRouterModel, cfg.GenkitExtractorModel)
	}

	// Reject duplicate keys, GENKIT_ENV=dev without override, bad scopes, and bad CIDRs.
	badCases := map[string]map[string]string{
		"duplicate key":        merge(requiredOnly(), "API_KEYS", validKey+","+validKey),
		"genkit dev blocked":   merge(requiredOnly(), "GENKIT_ENV", "dev"),
		"bad scope key":        merge(requiredOnly(), "API_KEY_SCOPES", "nothex=chat"),
		"unknown scope":        merge(requiredOnly(), "API_KEY_SCOPES", "0123456789ab=admin"),
		"invalid proxy CIDR":   merge(requiredOnly(), "TRUSTED_PROXY_CIDRS", "not-a-cidr"),
		"missing scope equals": merge(requiredOnly(), "API_KEY_SCOPES", "0123456789ab"),
	}
	for name, bad := range badCases {
		t.Run(name, func(t *testing.T) {
			if _, err := config.LoadFrom(env(bad)); err == nil {
				t.Fatalf("%s: expected error", name)
			}
		})
	}

	// GENKIT_ENV=dev is permitted only with explicit ALLOW_GENKIT_DEV=true.
	allowedDev := merge(merge(requiredOnly(), "GENKIT_ENV", "dev"), "ALLOW_GENKIT_DEV", "true")
	if _, err := config.LoadFrom(env(allowedDev)); err != nil {
		t.Fatalf("explicit ALLOW_GENKIT_DEV=true failed: %v", err)
	}

	// Redact credentials embedded in REPORT_API_URL in logs.
	redactedCfg, err := config.LoadFrom(env(merge(merge(requiredOnly(), "REPORT_TOOLS_ENABLED", "true"),
		"REPORT_API_URL", "https://user:supersecret@donations.example.org")))
	if err != nil {
		t.Fatalf("LoadFrom with report URL userinfo: %v", err)
	}
	if strings.Contains(redactedCfg.LogValue().String(), "supersecret") {
		t.Fatalf("REPORT_API_URL password leaked into log value: %s", redactedCfg.LogValue().String())
	}
}

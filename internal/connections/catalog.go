package connections

import "slices"

// CatalogEntry is one well-known connector Discover offers: a service whose
// key its URL makes, which Add declares in a project's auth.json, or an MCP
// server at its remote URL.
type CatalogEntry struct {
	// ID is the connection id the snapshots use, service:<name> or mcp:<name>.
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind is "service" or "mcp".
	Kind string `json:"kind"`
	// Credentials are a service's environment variable names, none for an MCP
	// server.
	Credentials []string `json:"credentials"`
	// URL is where a service's key is made, or an MCP server's remote endpoint.
	URL string `json:"url"`
}

// catalog is every connector Discover offers, whose services and MCP servers
// are named as a manifest writes them.
var catalog = []CatalogEntry{
	{ID: "service:stripe", Name: "Stripe", Kind: "service", Credentials: []string{"STRIPE_SECRET_KEY"}, URL: "https://dashboard.stripe.com/apikeys"},
	{ID: "service:openrouter", Name: "OpenRouter", Kind: "service", Credentials: []string{"OPENROUTER_API_KEY"}, URL: "https://openrouter.ai/settings/keys"},
	{ID: "service:openai", Name: "OpenAI", Kind: "service", Credentials: []string{"OPENAI_API_KEY"}, URL: "https://platform.openai.com/api-keys"},
	{ID: "service:anthropic", Name: "Anthropic", Kind: "service", Credentials: []string{"ANTHROPIC_API_KEY"}, URL: "https://console.anthropic.com/settings/keys"},
	{ID: "service:gemini", Name: "Gemini", Kind: "service", Credentials: []string{"GEMINI_API_KEY"}, URL: "https://aistudio.google.com/apikey"},
	{ID: "service:resend", Name: "Resend", Kind: "service", Credentials: []string{"RESEND_API_KEY"}, URL: "https://resend.com/api-keys"},
	{ID: "service:vercel", Name: "Vercel", Kind: "service", Credentials: []string{"VERCEL_TOKEN"}, URL: "https://vercel.com/account/tokens"},
	{ID: "service:supabase", Name: "Supabase", Kind: "service", Credentials: []string{"SUPABASE_ACCESS_TOKEN"}, URL: "https://supabase.com/dashboard/account/tokens"},
	{ID: "service:cloudflare", Name: "Cloudflare", Kind: "service", Credentials: []string{"CLOUDFLARE_API_TOKEN"}, URL: "https://dash.cloudflare.com/profile/api-tokens"},
	{ID: "service:sentry", Name: "Sentry", Kind: "service", Credentials: []string{"SENTRY_AUTH_TOKEN"}, URL: "https://sentry.io/settings/account/api/auth-tokens/"},
	{ID: "service:neon", Name: "Neon", Kind: "service", Credentials: []string{"NEON_API_KEY"}, URL: "https://console.neon.tech/app/settings/api-keys"},
	{ID: "service:context7", Name: "Context7", Kind: "service", Credentials: []string{"CONTEXT7_API_KEY"}, URL: "https://context7.com/dashboard"},
	{ID: "mcp:sentry", Name: "Sentry", Kind: "mcp", Credentials: []string{}, URL: "https://mcp.sentry.dev/mcp"},
	{ID: "mcp:context7", Name: "Context7", Kind: "mcp", Credentials: []string{}, URL: "https://mcp.context7.com/mcp"},
	{ID: "mcp:linear", Name: "Linear", Kind: "mcp", Credentials: []string{}, URL: "https://mcp.linear.app/mcp"},
	{ID: "mcp:notion", Name: "Notion", Kind: "mcp", Credentials: []string{}, URL: "https://mcp.notion.com/mcp"},
	{ID: "mcp:stripe", Name: "Stripe", Kind: "mcp", Credentials: []string{}, URL: "https://mcp.stripe.com"},
	{ID: "mcp:supabase", Name: "Supabase", Kind: "mcp", Credentials: []string{}, URL: "https://mcp.supabase.com/mcp"},
	{ID: "mcp:vercel", Name: "Vercel", Kind: "mcp", Credentials: []string{}, URL: "https://mcp.vercel.com"},
	{ID: "mcp:github", Name: "GitHub", Kind: "mcp", Credentials: []string{}, URL: "https://api.githubcopilot.com/mcp/"},
	{ID: "mcp:neon", Name: "Neon", Kind: "mcp", Credentials: []string{}, URL: "https://mcp.neon.tech/mcp"},
	{ID: "mcp:huggingface", Name: "Hugging Face", Kind: "mcp", Credentials: []string{}, URL: "https://huggingface.co/mcp"},
	{ID: "mcp:cloudflare-docs", Name: "Cloudflare Docs", Kind: "mcp", Credentials: []string{}, URL: "https://docs.mcp.cloudflare.com/mcp"},
}

// Catalog is every connector Discover offers.
func Catalog() []CatalogEntry {
	entries := slices.Clone(catalog)
	for index := range entries {
		entries[index].Credentials = slices.Clone(entries[index].Credentials)
	}
	return entries
}

// CatalogEntryByID is the entry with the connection id, or false when Discover
// does not offer it.
func CatalogEntryByID(id string) (CatalogEntry, bool) {
	index := slices.IndexFunc(catalog, func(entry CatalogEntry) bool { return entry.ID == id })
	if index < 0 {
		return CatalogEntry{}, false
	}
	entry := catalog[index]
	entry.Credentials = slices.Clone(entry.Credentials)
	return entry, true
}

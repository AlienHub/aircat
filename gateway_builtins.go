package main

// builtinUpstreams are the remote and local MCP services shown as recommendations.
// Each entry must be addable with the gateway's current authentication: a bearer
// token stored in the keychain, or no credential at all.
var builtinUpstreams = []builtinUpstream{
	{
		ID: "notion", Name: "Notion", URL: "https://mcp.notion.com/mcp", Auth: "keychain",
		Summary:   "搜索和更新 Notion 工作区",
		TokenHint: "在 Notion 开发者门户创建 MCP token。适用于 Business 和 Enterprise 工作区。",
		TokenEnv:  "NOTION_MCP_TOKEN",
	},
	{
		ID: "github", Name: "GitHub", URL: "https://api.githubcopilot.com/mcp/", Auth: "keychain",
		Summary:   "查看仓库、议题和拉取请求",
		TokenHint: "粘贴 GitHub Personal Access Token，并只授予需要的仓库权限。",
		TokenEnv:  "GITHUB_PAT",
	},
	{
		ID: "figma", Name: "Figma", URL: "http://127.0.0.1:3845/mcp", Auth: "none",
		Summary: "读取本机 Figma 桌面版中打开的设计。先在快速操作里启用桌面 MCP 服务。",
	},
	{
		ID: "linear", Name: "Linear", URL: "https://mcp.linear.app/mcp", Auth: "keychain",
		Summary:   "查找和管理议题、项目与文档",
		TokenHint: "在 Linear 的 Settings → Security & access 创建 API key。",
		TokenEnv:  "LINEAR_API_KEY",
	},
	{
		ID: "stripe", Name: "Stripe", URL: "https://mcp.stripe.com", Auth: "keychain",
		Summary:   "查询客户、产品和付款",
		TokenHint: "粘贴 Stripe 的 Agent API key。",
		TokenEnv:  "STRIPE_AGENT_API_KEY",
	},
}

type builtinUpstream struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	Summary   string `json:"summary"`
	Auth      string `json:"auth"`
	TokenHint string `json:"token_hint,omitempty"`
	TokenEnv  string `json:"token_env,omitempty"`
}

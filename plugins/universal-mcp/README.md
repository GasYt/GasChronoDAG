# ChronoDAG Universal MCP & Proxy Templates

Ready-to-use templates for **Claude Desktop**, **Cursor**, **Windsurf**, **Cline**, **Roo Code**, **DeepSeek**, **Hermes**, and **OpenHands**.

## Automated One-Command Installer

```bash
# Install into specific host(s) with automatic .bak backup & idempotent merge:
chronodag install claude-desktop
chronodag install cursor
chronodag install windsurf
chronodag install cline
chronodag install deepseek
chronodag install hermes
chronodag install generic

# Preview all host targets without writing:
chronodag install all --dry-run --print
```

## Host Config Locations

| Host | Target Config File | Format |
| :--- | :--- | :--- |
| **Claude Desktop** | `%APPDATA%\Claude\claude_desktop_config.json` (Win) / `~/Library/Application Support/Claude/claude_desktop_config.json` (macOS) | Standard `mcp-servers.json` |
| **Cursor** | `~/.cursor/mcp.json` or `.cursor/mcp.json` | Standard `mcp-servers.json` |
| **Windsurf** | `~/.codeium/windsurf/mcp_config.json` | Standard `mcp-servers.json` |
| **Cline / Roo Code** | `cline_mcp_settings.json` / `.roo/mcp.json` | Standard `mcp-servers.json` |
| **Hermes / OpenHands** | `mcp.json` / TOML `mcp_servers.chronodag` + `OPENAI_BASE_URL` proxy env | MCP JSON / TOML + Proxy Env |
| **DeepSeek Agents** | `source deepseek-proxy.env.sh` or `chronodag wrap -host deepseek -- <cmd>` | `DEEPSEEK_BASE_URL` / `OPENAI_BASE_URL` |

## Standard MCP JSON (`mcp-servers.json`)

```json
{
  "mcpServers": {
    "chronodag": {
      "command": "chronodag",
      "args": ["mcp-serve"]
    }
  }
}
```

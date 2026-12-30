# Tools Configuration

Omnipus's tools configuration is located in the `tools` field of `config.json`.

## Directory Structure

```json
{
  "tools": {
    "web": {
      ...
    },
    "mcp": {
      ...
    },
    "cron": {
      ...
    },
    "skills": {
      ...
    }
  }
}
```

## Sensitive Data Filtering

Before tool results are sent to the LLM, Omnipus can filter sensitive values (API keys, tokens, secrets) from the output. This prevents the LLM from seeing its own credentials.

See [Security for users](../security.md) for the user-facing limits and [operator security considerations](security-considerations.md#sensitive-value-filtering) for configuration details.

| Config | Type | Default | Description |
|--------|------|---------|-------------|
| `filter_sensitive_data` | bool | `true` | Enable/disable filtering |
| `filter_min_length` | int | `8` | Minimum content length to trigger filtering |

## Web Tools

Web tools are used for web search and fetching.

### Web Fetcher
General settings for fetching and processing webpage content.

| Config              | Type   | Default       | Description                                                                                   |
|---------------------|--------|---------------|-----------------------------------------------------------------------------------------------|
| `enabled`           | bool   | true          | Enable the webpage fetching capability.                                                       |
| `fetch_limit_bytes` | int    | 10485760      | Maximum size of the webpage payload to fetch, in bytes (default is 10MB).                     |
| `format`            | string | "plaintext"   | Output format of the fetched content. Options: `plaintext` or `markdown` (recommended).       |

### Brave

| Config        | Type   | Default | Description                                                |
|---------------|--------|---------|------------------------------------------------------------|
| `enabled`     | bool   | false   | Enable Brave search                                        |
| `api_key_ref` | string | -       | Env-var name of the Brave Search credential (see below)    |
| `base_url`    | string | empty   | Optional API URL. Empty uses `https://api.search.brave.com/res/v1/web/search`. |
| `max_results` | int    | 5       | Maximum number of results                                  |

Brave and Perplexity accept an optional `base_url` in their `tools.web` configuration section. Leave it empty to use the official endpoint. Ordinary searches and manual connection checks use the same configured endpoint and the same client setup for proxy and private-address protection. Each check creates a fresh HTTP client and does not follow redirects. When `sandbox.ssrf.enabled` is on, the shared protection against private/internal addresses still applies, including its configured exceptions. Use only a trusted API endpoint: Omnipus sends the provider's key there. Environment overrides are `OMNIPUS_TOOLS_WEB_BRAVE_BASE_URL` and `OMNIPUS_TOOLS_WEB_PERPLEXITY_BASE_URL`.

### DuckDuckGo

| Config        | Type | Default | Description               |
|---------------|------|---------|---------------------------|
| `enabled`     | bool | true    | Enable DuckDuckGo search  |
| `max_results` | int  | 5       | Maximum number of results |

### Baidu Search

Baidu Search uses the [Qianfan AI Search API](https://cloud.baidu.com/doc/qianfan-api/s/Wmbq4z7e5), which is AI-powered and optimized for Chinese-language queries.

| Config          | Type   | Default                                                | Description                                                |
|-----------------|--------|--------------------------------------------------------|------------------------------------------------------------|
| `enabled`       | bool   | false                                                  | Enable Baidu Search                                        |
| `api_key_ref`   | string | -                                                      | Env-var name of the Qianfan credential                     |
| `base_url`      | string | `https://qianfan.baidubce.com/v2/ai_search/web_search` | Baidu Search API URL                                       |
| `max_results`   | int    | 5                                                      | Maximum number of results                                  |

```json
{
  "tools": {
    "web": {
      "baidu_search": {
        "enabled": true,
        "api_key_ref": "BAIDU_QIANFAN_API_KEY",
        "max_results": 10
      }
    }
  }
}
```

### Perplexity

| Config        | Type   | Default | Description                                              |
|---------------|--------|---------|----------------------------------------------------------|
| `enabled`     | bool   | false   | Enable Perplexity search                                 |
| `api_key_ref` | string | -       | Env-var name of the Perplexity credential                |
| `base_url`    | string | empty   | Optional API URL. Empty uses `https://api.perplexity.ai/chat/completions`. |
| `max_results` | int    | 5       | Maximum number of results                                |

### Tavily

| Config         | Type   | Default    | Description                                                          |
|----------------|--------|------------|------------------------------------------------------------------------|
| `enabled`      | bool   | false      | Enable Tavily search                                                  |
| `api_key_ref`  | string | -          | Env-var name of the Tavily credential                                 |
| `base_url`     | string | -          | Custom Tavily API base URL                                            |
| `search_depth` | string | `advanced` | Depth **cap** for Tavily searches: `ultra-fast` < `fast` < `basic` < `advanced` (cheapest to costliest). See below. |
| `max_results`  | int    | 5          | Maximum number of results                                             |

`search_depth` is a ceiling, not a fixed value. When an agent's `search_web` call asks for a `depth` (`low`/`medium`/`high`, mapped to Tavily's `fast`/`basic`/`advanced`), Omnipus clamps it down to this ceiling if it asks for more — it is never raised above it. When the agent's call carries no `depth` at all, Omnipus searches at this ceiling directly. A brand-new install ships `basic` (Tavily's cheapest tier); if the key is ever missing or empty — including on an install upgrading from before this setting existed — Omnipus falls back to `advanced`, the depth the code used unconditionally before this release, so an existing install's search depth (and its Tavily bill) does not change on upgrade. Deeper searches cost more per call, so this is also the operator's cost ceiling for Tavily. Env var: `OMNIPUS_TOOLS_WEB_TAVILY_SEARCH_DEPTH`.

### GLM Search

| Config          | Type   | Default                                           | Description                              |
|-----------------|--------|---------------------------------------------------|------------------------------------------|
| `enabled`       | bool   | false                                             | Enable GLM Search                        |
| `api_key_ref`   | string | -                                                 | Env-var name of the GLM API credential   |
| `base_url`      | string | `https://open.bigmodel.cn/api/paas/v4/web_search` | GLM Search API URL                       |
| `search_engine` | string | `search_std`                                      | Search engine type                       |
| `content_size`  | string | `medium`                                          | Depth **cap** for GLM searches: `medium` or `high` (GLM has no `low` value). See below. |
| `max_results`   | int    | 5                                                 | Maximum number of results                |

`content_size` works the same way as Tavily's `search_depth` above: it is the operator's ceiling on GLM's own `content_size` field. An agent's `search_web` call asking for `depth` `medium` or `high` is clamped down to this ceiling if it asks for more; a call with no `depth` uses the ceiling directly. GLM has no `low` value at all — a `search_web` call asking for `depth: "low"` is refused outright before any request reaches GLM (see the `search_web` parameters below), never silently upgraded to `medium`. Shipped default and the value existing installs are migrated onto are both `medium`, the value the code used unconditionally before this release. Env var: `OMNIPUS_TOOLS_WEB_GLM_CONTENT_SIZE`.

> **Note:** `api_key_ref` stores the name of an environment variable whose value is resolved from the encrypted credential store. The legacy plaintext `api_key` and older `api_keys[]` forms are dropped by the loader. See [providers and models](../providers-and-models.md) for the user-facing provider model.

### Additional Web Settings

| Config                   | Type     | Default | Description                                                    |
|--------------------------|----------|---------|----------------------------------------------------------------|
| `prefer_native`          | bool     | true    | Prefer provider's native search over configured search engines |
| `private_host_whitelist` | string[] | `[]`    | Private/internal hosts allowed for web fetching                |

### Default and fallback search provider

Omnipus tries one search provider first (the default) and, if that call fails, can try a second (the fallback). In **Settings → Providers**, use **Change** on the **Default search** or **Fallback** card to choose a service; **Fallback** also offers **None**. These choices are stored as `tools.web.default_provider` and `tools.web.fallback_provider` in `config.json`.

Saving a web-search API key in **Settings → Providers** sets that provider's `enabled: true`.

Removing a saved search key deletes its encrypted entry, clears the service's credential reference and loaded environment value, and switches that service off. Your default and fallback choices are retained; removal does not choose a replacement or revoke the key at the provider. A shared key, a custom credential reference, or undecided search roles blocks removal without changing the saved configuration. Removal requires the same password confirmation as saving in local mode. If a later deletion, reload or audit step fails, the operation reports the persisted change instead of claiming success.

A manual connection check makes one potentially chargeable search for `Omnipus` through the addressed service, using its saved key and a minimal result request. It never falls back, rotates keys or retries. The total request deadline is at most 15 seconds, including waits for configuration locks; a shorter provider-client timeout still applies. A disconnected client cancels the check. A check cancelled or timed out before admission makes no search and consumes no server cooldown. Each service admits only one check at a time and one new check every 30 seconds, including admitted attempts that fail. Checks require a saved key and a usable, switched-on service. Results are temporary diagnostics, not saved health or changes to the service's readiness, roles or enabled setting.

The server refuses key removal and connection checks while `gateway.dev_mode_bypass` is active. Disable development authentication bypass and sign in before retrying. Ordinary key saves retain their existing confirmation requirements.

### `search_web` tool parameters

At runtime, the real tool name is `search_web`. `query`, `count` and `range` are always offered. `depth`, `include_domains` and `exclude_domains` are offered together, only when the provider Omnipus would use for this call honours depth or site filters (at least one of the two); `provider` is offered only when two or more search providers are enabled and usable.

| Field              | Type            | Required | Description |
|---------------------|-----------------|----------|-------------|
| `query`             | string          | yes      | Search query string |
| `count`             | integer         | no       | Number of results to return, 1-10. Default: `10`. Out-of-range values are rejected, not clamped. |
| `range`             | string          | no       | Optional time filter: `d` (day), `w` (week), `m` (month), `y` (year) |
| `depth`             | string          | no       | Result depth: `low`, `medium` or `high`. Tavily maps these to `fast`/`basic`/`advanced`; Perplexity sets `search_context_size`; GLM refuses `low`. Present only under the condition above. |
| `include_domains`   | array of string | no       | Restrict results to these domains (max 10). Present only under the condition above; refused (see below) when the provider that would run the call cannot honour it. |
| `exclude_domains`   | array of string | no       | Domains to avoid (max 10). Present only under the condition above. A soft preference, not a requirement: if the provider that runs the call can't honour it, the search still runs and the result notes the omission — it is never refused for this alone. |
| `provider`          | string          | no       | Name a specific configured provider to run this call, overriding the operator's Default/Fallback order. Present only when two or more providers are enabled and usable. |

If `range` is omitted, Omnipus performs an unrestricted search.

**When a parameter is refused.** `depth` and `include_domains` are checked before any request is sent to the provider that would run the call. The call is refused outright — naming every other configured provider that does support it — when: the provider has no depth (or site-filter) support at all, or the provider is GLM and the requested `depth` is `low` (GLM has no `low` value). Note the asymmetry with `exclude_domains`, which is never refused this way. A provider that supports only one of depth or site filters still offers all three fields — for example Exa, which honours site filters but not depth — so asking Exa for a `depth` hits this refusal even though `depth` was present in the schema.

### Example `search_web` call

```json
{
  "query": "ai agent news",
  "count": 10,
  "range": "w",
  "depth": "high"
}
```

### Example capability refusal

Asking for a `depth` when the provider that would run the call has no depth support at all — for example Brave as the default, with Tavily also configured — is refused before any request is sent:

```
search failed
- brave (default): rejected: depth is not supported
Providers that support depth: tavily
```

## Agent-facing task and plan tools

`get_task`, `get_plan`, `get_goal`, `update_plan` and `set_agent_permissions` have no `tools.*` switch of their own. They follow the normal `sandbox.tool_policies` ceiling and per-agent overrides, like every other built-in tool. On a fresh install `get_task`, `get_plan`, `get_goal` and `update_plan` are `allow`, and `set_agent_permissions` is `ask`.

## Browser Tools

Each workspace has its own browser: a separate Chrome process with its own profile directory on disk, holding its own cookies and its own logins. A workspace cannot see or use another workspace's. Agents on one workspace share that workspace's browser.

`tools.browser.take_control_enabled` (bool, default `true`) lets people use the browser through its panel. Set it to `false` to let people watch without clicking, typing or using the tab controls. `tools.browser.control_idle_release` no longer applies; you can remove it.

`tools.browser.enabled` (bool, default `true`) is the switch for the built-in browser tools. With `false`, agents are not offered those tools, and Omnipus starts no Chrome for browsing — not at start, not on first use, not when someone opens the panel. This switch does not disable browser tools from connected tool servers. A browser that is already open is closed. The switch takes effect when you save the configuration file; an open live browser panel stays open with "The browser is switched off in the settings (tools.browser.enabled) — an operator can turn it back on." and a Retry button. After the switch is back to `true` and the change has been applied, select Retry to reconnect. Retry does not change the setting; while browsing is off, it shows the same notice again. Saving applies the switch without a gateway restart when hot reload was enabled at startup (`gateway.hot_reload: true`, the default) and the reload succeeds; otherwise, restart the gateway. Tool policies set for browser tools are kept as they are, so `true` brings the browser back under the same rules. While the browser is off, **Skills & Tools** and an agent's **Tools** tab still list the browser tools with their saved permission; that is the permission kept for later, not a sign that agents can use them. Word, Excel and PowerPoint previews (`preview_document`) are not affected: they run their own hidden Chrome, reading only `tools.browser.exec_path`, `tools.browser.profile_dir`, `tools.browser.prefer_packaged` and `tools.browser.trust_path_chrome` from the browser configuration. See [browser](../browser.md).

**Updating an existing installation:** before this change, `tools.browser.enabled: false` prevented browser warm-up at startup, but did not remove the browser tools or prevent browsing on first use — only the Chrome pre-started at boot read the switch. This version honours the switch: if an installation already has `false` saved, its agents lose the built-in browser when it updates, until an operator sets `tools.browser.enabled` back to `true` in the configuration file the gateway uses. By default, that file is named `config.json` in the Omnipus data folder; `OMNIPUS_HOME` selects another data folder, and `OMNIPUS_CONFIG` can select a different configuration file. Saving applies the switch without a gateway restart when hot reload was enabled at startup (`gateway.hot_reload: true`, the default) and the reload succeeds. Otherwise, restart the gateway to load the change. If `OMNIPUS_TOOLS_BROWSER_ENABLED` is set, its value overrides the value in the configuration file.

All keys in the table below are **whole seconds, written as a plain number** — a duration string such as `"15m"` is a config file that will not load at all.

| Config | Type | Default | Description |
|--------|------|---------|-------------|
| `tools.browser.idle_ttl` | int (seconds) | `300` (5 minutes) | How long one TAB may sit with nobody watching it and no tool touching it before it is closed. A negative value turns per-tab reaping off. |
| `tools.browser.idle_close_ttl` | int (seconds) | `900` (15 minutes) | How long a whole BROWSER may sit with no tabs, nobody watching and nothing running before the Chrome process itself is closed. The profile stays on disk, but a website can expire its sign-in. There is no way to switch this off: `0` and any negative value both mean "use the default", never "never close". |
| `tools.browser.cache_trim_interval` | int (seconds) | `3600` (1 hour) | How often closed profiles are swept for disposable browser cache. This is a sweep frequency, not a size limit — see [browser](../browser.md). |

Both `tools.browser.idle_close_ttl` and `tools.browser.cache_trim_interval` take effect when you save settings; the gateway does not need a restart. Changing `tools.browser.idle_close_ttl` does not disturb a browser that is already open — it changes how long the next idle one is given. A change to `tools.browser.cache_trim_interval` is picked up by the running sweep within about fifteen seconds, including when you shorten it below the time already elapsed since the last sweep — in that case the next sweep runs almost immediately rather than waiting out the old, longer interval.

Saving a changed setting under `tools.browser`, or a changed `gateway.port`, closes the open tabs if it changes the setup the browser runs with. These browser settings leave them open: `persist_session`, `idle_close_ttl`, `cache_trim_interval`, `actionability_gate`, and those that start with `webrtc_` or `warm_`. Setting `enabled` to `false` closes the browser. The profile is kept, but websites can expire a sign-in. A change of `profile_dir` takes effect after a restart and uses whatever is already stored there. Removing the last agent allowed to browse also closes the workspace's browser.

## Bash tool

`bash` is the shell-command tool. It has no `tools.exec` feature switch: it is registered for every agent and governed by the global and per-agent Allow, Ask, or Deny policies. Set its policy to Deny to block shell commands, or Ask to require approval. See [sandbox configuration](sandbox-config.md) for the process boundary and [tools](../tools.md) for policy behavior.

## Cron Tool

The cron tool is used for scheduling periodic tasks.

| Config                 | Type | Default | Description                                    |
|------------------------|------|---------|------------------------------------------------|
| `exec_timeout_minutes` | int  | 5       | Execution timeout in minutes, 0 means no limit |
| `allow_command`        | bool | false   | Allow cron tasks to execute shell commands      |

## MCP Tool

The MCP tool enables integration with external Model Context Protocol servers.

### Tool Discovery (Lazy Loading)

When connecting to multiple MCP servers, exposing hundreds of tools simultaneously can exhaust the LLM's context window
and increase API costs. The **Discovery** feature solves this by keeping MCP tools *hidden* by default.

Instead of loading all tools, the LLM is provided with a lightweight search tool (using BM25 keyword matching or Regex).
When the LLM needs a specific capability, it searches the hidden library. A tool loaded for a session stays advertised
for that session beyond the discovery promotion lifetime (`ttl`). The TTL remains discovery bookkeeping, not a timer
that removes a session's loaded definition. Another session does not inherit the load.

Current permissions, server/tool assignments and registration still apply. Denying a loaded tool, removing its assignment
or disconnecting its server removes access. An unrelated configuration reload preserves a still-valid session load.
Goal-setting requests may temporarily narrow the offered list; ordinary requests resume the session's loaded list.
Retention does not advertise every allowed tool on the first request.

### Global Config

| Config      | Type   | Default | Description                                  |
|-------------|--------|---------|----------------------------------------------|
| `enabled`   | bool   | false   | Enable MCP integration globally              |
| `discovery` | object | `{}`    | Configuration for Tool Discovery (see below) |
| `servers`   | object | `{}`    | Map of server name to server config          |

### Discovery Config (`discovery`)

| Config               | Type | Default | Description                                                                                                                       |
|----------------------|------|---------|-----------------------------------------------------------------------------------------------------------------------------------|
| `enabled`            | bool | false   | Global default: if `true`, all MCP tools are hidden and loaded on-demand via search; if `false`, all tools are loaded into context. Individual servers can override this with the per-server `deferred` field. |
| `ttl`                | int  | 5       | Discovery promotion lifetime in tool rounds — one round is one pass of tool execution inside an agent's turn, so a turn with several tool steps burns several. A tool a session has loaded stays advertised for that session beyond this lifetime. |
| `max_search_results` | int  | 5       | Maximum number of tools returned per search query                                                                                 |
| `use_bm25`           | bool | true    | Let `ToolSearch` match natural-language and keyword queries. **Warning**: consumes more resources than regex search |
| `use_regex`          | bool | false   | Let `ToolSearch` match regular-expression queries |

> **Note:** If `discovery.enabled` is `true`, you MUST enable at least one search engine (`use_bm25` or `use_regex`),
> otherwise the application will fail to start.

### Per-Server Config

| Config     | Type    | Required | Description                                                                                                                                                     |
|------------|---------|----------|-----------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `enabled`  | bool    | yes      | Enable this MCP server                                                                                                                                          |
| `deferred` | *bool   | no       | Override deferred mode for this server only. `true` = tools are hidden and discoverable via search; `false` = tools are always visible in context. The field is a `*bool` — **omitted/null** (`nil`) means *use the global `discovery.enabled` setting*; an explicit `true` or `false` overrides the global for this server only. |
| `type`     | string  | no       | Transport type: `stdio`, `sse`, `http`                                                                                                                          |
| `command`  | string  | stdio    | Executable command for stdio transport                                                                                                                          |
| `args`     | array   | no       | Command arguments for stdio transport                                                                                                                           |
| `env`      | object  | no       | Environment variables for stdio process                                                                                                                         |
| `env_file` | string  | no       | Path to environment file for stdio process                                                                                                                      |
| `url`      | string  | sse/http | Endpoint URL for `sse`/`http` transport                                                                                                                         |
| `headers`  | object  | no       | HTTP headers for `sse`/`http` transport                                                                                                                         |

### Transport Behavior

If `type` is omitted, transport is auto-detected: a `url` being set implies `sse`; a `command` being set implies `stdio`. Both `http` and `sse` use `url` plus optional `headers`. The `env` and `env_file` fields are only applied to `stdio` servers.

### Where `npx` and `uvx` keep their downloads

When the kernel protection is active on Linux (**Settings → Sandbox & network** shows it), a `stdio` server cannot write to the home folder, where `npx` and `uvx` normally keep downloaded packages. Omnipus then fills missing download settings with paths under `cache/mcp` in its data folder. The settings are the environment variables `npm_config_cache`, `UV_CACHE_DIR`, `UV_TOOL_DIR` and `UV_PYTHON_INSTALL_DIR`. Your settings in `env` or `env_file` take precedence; the server must be able to write there.

An empty cache may require another download. Omnipus deletes its cache when the server is removed, unless a server with the same name has been added again. If that fails, the message says so and offers **Retry**. After a restart, Omnipus no longer remembers what was left, and it can stay in the data folder.

The first start downloads the program and can take longer than the 15 seconds Omnipus normally waits. If it fails, choose **Retry** at the server: Omnipus then waits up to 2 minutes for a server it starts itself. Ending the test and connecting the server can take a little longer. If the local program exits on its own before the deadline and its last normal start failed, Retry may clear its unfinished `npx` installation once and try again. It clears only the default npm cache's `npx` installation, not a different cache path. If the server or all MCP servers are switched off, the server is only tested, not connected. If a try fails, the page shows a general message; the details are in the server log. A server that takes longer than 15 seconds to start, even with the program installed, is not connected automatically, and Retry does not change that. If a remote address never answers, **Test** and **Retry** normally report failure after about 12 seconds. Switching it on saves the setting first. The connection attempt can then take about 17 seconds; if it fails, expand the service to see the reason. If a reverse proxy in front of Omnipus ends requests earlier than after 2 minutes, the page can show an error although the server is still starting; reload the page after a while.

While a connected server that is switched on does not answer, saving other settings can take about 20 seconds; switch the server off until it works again.

When the protection is not active, and on macOS and Windows, Omnipus sets none of these variables and creates no folder: `npx` and `uvx` use the home folder or the folders you set yourself.

### Ports a server can reach

When the kernel protection is active on Linux with kernel 6.7 or newer, a `stdio` server can connect only to TCP ports 53, 80 and 443, the preview range (`18000–18999` by default) and Omnipus's own ports: the gateway port and, if configured, those for browser video and for the sign-in through the platform. A server that talks to a database on another port, such as PostgreSQL (5432) or Redis (6379), cannot reach it. There is no port setting for a single server. God Mode lifts the port limit for commands. Connected servers keep it, also in God Mode. If a server needs another port, for example for a database, run Omnipus with the sandbox off. This turns off the sandbox for all agents and connected servers, not only for this one. See [Sandbox configuration](sandbox-config.md#modes). God Mode is one switch for the whole of Omnipus, under **Settings → Protection**; turning it on for the first time can need a restart (see [God Mode](../security.md#god-mode)). Servers with a `url` are not affected.

### Configuration Examples

#### 1) Stdio MCP server

```json
{
  "tools": {
    "mcp": {
      "enabled": true,
      "servers": {
        "filesystem": {
          "enabled": true,
          "command": "npx",
          "args": [
            "-y",
            "@modelcontextprotocol/server-filesystem",
            "/tmp"
          ]
        }
      }
    }
  }
}
```

#### 2) Remote SSE/HTTP MCP server

```json
{
  "tools": {
    "mcp": {
      "enabled": true,
      "servers": {
        "remote-mcp": {
          "enabled": true,
          "type": "sse",
          "url": "https://example.com/mcp",
          "headers": {
            "Authorization": "Bearer YOUR_TOKEN"
          }
        }
      }
    }
  }
}
```

#### 3) Massive MCP setup with Tool Discovery enabled

*In this example, the model sees `ToolSearch`. It can search for and unlock GitHub or Postgres tools
dynamically only when requested by the user.*

```json
{
  "tools": {
    "mcp": {
      "enabled": true,
      "discovery": {
        "enabled": true,
        "ttl": 5,
        "max_search_results": 5,
        "use_bm25": true,
        "use_regex": false
      },
      "servers": {
        "github": {
          "enabled": true,
          "command": "npx",
          "args": [
            "-y",
            "@modelcontextprotocol/server-github"
          ],
          "env": {
            "GITHUB_PERSONAL_ACCESS_TOKEN": "YOUR_GITHUB_TOKEN"
          }
        },
        "postgres": {
          "enabled": true,
          "command": "npx",
          "args": [
            "-y",
            "@modelcontextprotocol/server-postgres",
            "postgresql://user:password@localhost/dbname"
          ]
        },
        "slack": {
          "enabled": true,
          "command": "npx",
          "args": [
            "-y",
            "@modelcontextprotocol/server-slack"
          ],
          "env": {
            "SLACK_BOT_TOKEN": "YOUR_SLACK_BOT_TOKEN",
            "SLACK_TEAM_ID": "YOUR_SLACK_TEAM_ID"
          }
        }
      }
    }
  }
}
```

#### 4) Mixed setup: per-server deferred override

*Discovery is enabled globally, but `filesystem` is pinned as always-visible while `context7` follows the global
default (deferred). `aws` explicitly opts in to deferred mode even though it is the same as the global default.*

```json
{
  "tools": {
    "mcp": {
      "enabled": true,
      "discovery": {
        "enabled": true,
        "ttl": 5,
        "max_search_results": 5,
        "use_bm25": true
      },
      "servers": {
        "filesystem": {
          "enabled": true,
          "command": "npx",
          "args": ["-y", "@modelcontextprotocol/server-filesystem", "/workspace"],
          "deferred": false
        },
        "context7": {
          "enabled": true,
          "command": "npx",
          "args": ["-y", "@upstash/context7-mcp"]
        },
        "aws": {
          "enabled": true,
          "command": "npx",
          "args": ["-y", "aws-mcp-server"],
          "deferred": true
        }
      }
    }
  }
}
```

> **Tip:** `deferred` on a per-server basis is independent of `discovery.enabled`. You can keep
> `discovery.enabled: false` globally (all tools visible by default) and still mark individual
> high-volume servers as `"deferred": true` to avoid polluting the context with their tools.

## Skills Tool

The skills tool configures skill discovery and installation via registries like ClawHub.

### Registries

| Config                                 | Type   | Default              | Description                                                                                  |
|----------------------------------------|--------|----------------------|----------------------------------------------------------------------------------------------|
| `registries.clawhub.enabled`           | bool   | true                 | Enable ClawHub registry                                                                      |
| `registries.clawhub.base_url`          | string | `https://clawhub.ai` | ClawHub base URL                                                                             |
| `registries.clawhub.auth_token_ref`    | string | `""`                 | Env-var name of the Bearer token (resolved from the credential store at boot; never store the token value here) |
| `registries.clawhub.search_path`       | string | `""`                 | Search API path                                                                              |
| `registries.clawhub.skills_path`       | string | `""`                 | Skills API path                                                                              |
| `registries.clawhub.download_path`     | string | `""`                 | Download API path                                                                            |
| `registries.clawhub.timeout`           | int    | 0                    | Request timeout in seconds (0 = default)                                                     |
| `registries.clawhub.max_zip_size`      | int    | 0                    | Max skill zip size in bytes (0 = default)                                                    |
| `registries.clawhub.max_response_size` | int    | 0                    | Max API response size in bytes (0 = default)                                                 |

### GitHub Integration

| Config             | Type   | Default | Description                                                                  |
|--------------------|--------|---------|------------------------------------------------------------------------------|
| `github.proxy`     | string | `""`    | HTTP proxy for GitHub API requests                                           |
| `github.token_ref` | string | `""`    | Env-var name of the GitHub personal access token (resolved from the credential store at boot) |

### Search Settings

| Config                    | Type | Default | Description                                |
|---------------------------|------|---------|--------------------------------------------|
| `max_concurrent_searches` | int  | 2       | Max concurrent skill search requests       |
| `search_cache.max_size`   | int  | 50      | Max cached search results                  |
| `search_cache.ttl_seconds`| int  | 300     | Cache TTL in seconds                       |

### Configuration Example

```json
{
  "tools": {
    "skills": {
      "registries": {
        "clawhub": {
          "enabled": true,
          "base_url": "https://clawhub.ai",
          "auth_token_ref": "CLAWHUB_BEARER_TOKEN"
        }
      },
      "github": {
        "proxy": "",
        "token_ref": "GITHUB_PERSONAL_ACCESS_TOKEN"
      },
      "max_concurrent_searches": 2,
      "search_cache": {
        "max_size": 50,
        "ttl_seconds": 300
      }
    }
  }
}
```

## Environment Variables

All configuration options can be overridden via environment variables with the format `OMNIPUS_TOOLS_<SECTION>_<KEY>`:

| Variable | Effect |
|---|---|
| `OMNIPUS_TOOLS_WEB_BRAVE_ENABLED=true` | Enable Brave search |
| `OMNIPUS_TOOLS_CRON_EXEC_TIMEOUT_MINUTES=10` | Set cron exec timeout |
| `OMNIPUS_TOOLS_MCP_ENABLED=true` | Enable MCP integration |

Note: Nested map-style config (for example `tools.mcp.servers.<name>.*`) is configured in `config.json` rather than
environment variables.

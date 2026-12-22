# 🦎 AxolCode

**gills out · code in** — an open-source agentic assistant for your terminal.
It writes code, researches things, runs commands, and — like the axolotl it is
named after — regrows whatever you break.

AxolCode talks straight to the models *you* run: any OpenAI-compatible
(`/v1/chat/completions`) or Anthropic-style (`/v1/messages`) endpoint, local
runtimes included. No cloud account required. Ever.

## Install (Linux, amd64)

```sh
curl -fsSL https://raw.githubusercontent.com/larsn03/axolcode/main/install.sh | bash
```

That drops `~/.local/bin/axol` in place. From source instead:

```sh
git clone https://github.com/larsn03/axolcode && cd axolcode
make build      # -> bin/axol
```

## Start

```sh
axol doctor     # checks config, model endpoints, SearXNG
axol            # opens the TUI in the current directory
```

First run writes a starter config to `~/.axolcode/config.yaml`. Point a
provider at your runtime and go:

```yaml
model: mybox/qwen3-coder:30b

providers:
  mybox:
    type: openai            # openai | anthropic
    base_url: http://localhost:11434/v1
    # api_key_env: MYBOX_KEY     # or api_key: ...
    models:
      - id: qwen3-coder:30b
        context: 32768
        max_output: 8192

search:
  provider: searxng
  max_results: 8
  searxng:
    base_url: http://localhost:8080   # your instance; needs format=json enabled
```

## What it does

- **Agentic loop with real tools** — bash (foreground & background), read /
  write / edit files, glob, grep (ripgrep-aware), `web_search` + `web_fetch`,
  todo planning, and `ask_user` when it needs you.
- **Permission modes** — `manual` (approve each change), `accept_edits`,
  `plan` (read-only thinking mode), `yolo`. Rules like
  `Bash(git status*)` or `edit(./src/**)` let you allow/ask/deny precisely;
  pressing **a** on a prompt saves the suggested rule.
- **SSH mode** — `axol --ssh workbox` runs the exact same tools against a
  remote project over SSH/SFTP. Nothing to install on the remote; your TUI and
  model stay local.
- **Sessions** — every transcript lives in `~/.axolcode/sessions/` as JSONL.
  `/resume` gives you a searchable picker and picks up with full context.
- **Skills** — `SKILL.md` bundles in `.axolcode/skills/`, `.agents/skills/` or
  `~/.axolcode/skills/`, invoked with `/skill:<name>`.
- **MCP** — plug in Model Context Protocol servers (stdio or HTTP); their
  tools appear next to the built-ins.
- **Hooks** — run your own commands on `pre_tool_use`, `post_tool_use`,
  `session_end`; a pre-hook can block a call.
- **Memory** — durable instructions in `AGENTS.md` (global
  `~/.axolcode/AGENTS.md` plus per-project). Edit it, AxolCode reads it.
- **Context care** — live context meter in the header, `/context` breakdown,
  and automatic compaction before you hit the window limit.

## Commands & keys

| | |
|---|---|
| `enter` | send · `esc` interrupt current turn / clear input · `ctrl+c` quit |
| `pgup` / `f` | scroll transcript history |
| `y` / `n` / `a` | answer permission prompts (`a` = always allow suggested rule) |
| `/model [ref]` · `/mode [m]` | switch model / permission mode |
| `/resume` · `/compact` · `/context` | session management |
| `/skill:<name>` · `/skills` | use skill bundles |
| `/mcp` · `/todos` · `/help` | status and help |

## Requirements

Linux (amd64). No root, no node, no telemetry. `ripgrep` optional (grep
falls back to `grep`). A [SearXNG](https://github.com/searxng/searxng)
instance with `format=json` enabled is needed for `web_search`.

## State

Everything AxolCode knows lives under `~/.axolcode/`:
`config.yaml`, `sessions/`, `history/`, `logs/`, `skills/`, `known_hosts`.
Override the location with `AXOLCODE_HOME`.

## License

[MITNC — MIT No Claude](LICENSE). You may use, modify and distribute this
software under MIT terms, with one extra condition aimed squarely at
Anthropic: they may not use it to train or improve ML models, or to ship a
substantially similar product. Everyone else keeps plain MIT freedom.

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
axol .          # same thing, explicit
axol ~/code/thing   # work on another project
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
        # reasoning_effort: high        # none|minimal|low|medium|high
        # inputs: [text, images]        # declared modalities (default: text)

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
- **Engineering discipline** — inspect before you change: the agent reads
  files first, patches them with exact-match edits instead of whole-file
  rewrites, changes only what the task requires, verifies with the project's
  own build/test commands, keeps throwaway scratch files in `/tmp`, and
  never commits unless you ask.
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
- **MCP** — Model Context Protocol servers (stdio or HTTP), connected on
  demand: nothing dials at startup, `axol doctor` probes reachability, and
  the agent itself runs `mcp_connect` when a task needs a server — its
  tools then appear next to the built-ins as `mcp.<server>.<tool>`.
- **Hooks** — run your own commands on `pre_tool_use`, `post_tool_use`,
  `session_end`; a pre-hook can block a call.
- **Memory** — durable instructions in `AGENTS.md` (global
  `~/.axolcode/AGENTS.md` plus per-project). Edit it, AxolCode reads it.
  Want more system prompt without touching the agent's own voice? Drop
  extra standing instructions in `APPEND_SYSTEM.md` (same locations) and
  they ride along every turn.
- **Context care** — live context meter in the header, `/context` breakdown,
  and automatic compaction before you hit the window limit.
- **Thinking, your way** — models that reason (OpenAI-style
  `reasoning_content` or Anthropic thinking blocks) get their trace rendered
  as a distinct italic violet block with a per-model `reasoning_effort`
  setting; **ctrl+t** hides/shows all thinking blocks.
- **Comfy transcript** — answers are rendered as rich markdown (headings,
  code blocks, tables); tool call previews stay as one-line summaries and
  **ctrl+o** expands/collapses their output; `/new` starts a fresh session
  while the old one stays resumable — and `/resume` restores the transcript
  on screen exactly as you left it.
- **@-references** — `@README.md` or `@src/util/` in any message attaches
  that file (or a directory listing) to what the model sees, as a bounded
  excerpt it can read further with its own tools; tab completes paths, and
  it works the same on SSH projects.
- **Eyes and documents** — `@photo.png` sends a real image attachment when
  your model declares `inputs: [text, images]` (local vision models
  included); `@paper.pdf` and `@notes.docx` arrive as extracted text
  (pdftotext / unzip). Non-vision models get a polite note instead.
- **Knows its workspace** — the status bar shows the project directory
  (`axol .` just works, the agent won't ask "which folder is this?"), and
  the agent keeps its playground in `/tmp` instead of cluttering your repo.
  ESC truly stops a turn mid-stream.
- **Tidy input** — pasting a link or a wall of text never floods the
  prompt: it becomes a small `[link #1]` / `[pasted #2]` chip and only
  expands into full content when sent; pasting a file path or a
  `file://…` URI turns straight into an `@mention`; a screenshot copied
  from any app lands as `[image #1]` — `ctrl+v` pulls it off the system
  clipboard and a vision model actually sees it. In the transcript,
  mentions render as compact purple `⛁` chips. Two-finger scrolling never
  leaks escape crumbs into your text. And since the app needs the mouse for
  all that, **you can still highlight anything**: drag over the transcript
  and release — the selection is copied to your system clipboard (`esc`
  clears the highlight). Prefer the old way? `ui.mouse: false` hands the
  mouse back to your terminal.

## Commands & keys

| | |
|---|---|
| `enter` | send · `esc` interrupt current turn / clear input · `ctrl+c` quit |
| `pgup` / `f` | scroll transcript history |
| `@path` | attach a file or folder to your message — tab completes paths |
| `paste` | links/bulk text become chips — expanded only when sent |
| `ctrl+v` | paste from the system clipboard (images land as attachments) |
| `ctrl+t` / `ctrl+o` | show/hide thinking blocks · show/hide tool output |
| `↑` / `↓` | recall your sent prompts — `↑` from an empty input, `↓` back to fresh |
| `ctrl+←` / `ctrl+→` | jump by words in the prompt |
| `shift+←→` / `ctrl+shift+←→` | mark characters / whole words — typing replaces the mark |
| mouse drag | mark text in transcript **or** prompt — release copies it to your clipboard |
| `y` / `n` / `a` | answer permission prompts (`a` = always allow suggested rule) |
| `/model [ref]` · `/mode [m]` | switch model / permission mode |
| `/resume` · `/new` · `/compact` · `/context` | session management |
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

[MIT](LICENSE). Free to use, modify and distribute — the classic MIT terms,
no fine print.

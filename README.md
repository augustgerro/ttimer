# ttimer

Fast, lightweight CLI timer and POSIX process `timeout` supervisor written in Go with an inline, responsive progress bar.

## Features

- **Inline Rendering (Zero Fullscreen)**: Draws strictly in the active terminal flow (`\r\033[K`) and scales dynamically to terminal width (`TermWidth - 1`) without wrapping or entering alternate screen buffers (`\033[?1049h`).
- **Pomodoro & Multi-Goal Queue (`--pomo`, `--goal`, `--break`)**: Run a default 25m sprint with a `🍅` icon, chain `;`-separated goals with per-task durations or automatic splits, add new goals mid-session with `g`, and optionally insert relax breaks via `--break` / `TTIMER_BREAK`.
- **Inline Achievement Notes (`a`)**: Capture notes during a session without leaving the timer; notes stay visible in your terminal scrollback when the timer exits.
- **Dynamic Adaptive Step Scale**: Press `↑` / `↓` to adjust remaining time on the fly using steps scaled to the current total (`<1m → 5s`, `<15m → 1m`, `<90m → 5m`, `<12h → 30m`, `≥12h → 1h`, floored at `1s`).
- **Process Supervisor**: Drop-in GNU `timeout` replacement (`ttimer 30m ./script.sh`) with custom cbreak termios (`ISIG` preserved so `Ctrl+C` always interrupts) and a 1-line child output preview on TTY.
- **Pure Go & Multi-Arch**: Zero CGO (`CGO_ENABLED=0`), static binary, instant startup.

## Installation

### Via Homebrew (Recommended)
```bash
brew tap augustgerro/ttimer https://github.com/augustgerro/ttimer.git
brew install ttimer
```

### From Source
```bash
git clone https://github.com/augustgerro/ttimer.git
cd ttimer
make install
```
Installs `ttimer` and alias `t` to `~/.local/bin/`.

## Usage

### 1. Standalone Countdown Timer
```bash
# Simple countdown
ttimer 30m
t 3h

# Pomodoro preset (defaults to 25m, coral bar + 🍅 icon, works with or without --goal)
ttimer --pomo
ttimer --pomo 15m --goal "Fix auth race"

# Multi-goal queue (tasks auto-advance with a bell on completion)
ttimer --pomo --goal "Fix auth race (5m); Fix Landing page (10m); Develop a feature N (30m)"

# Evenly split a positional duration across goals
ttimer 45m --goal "Design; Implement; Verify"

# Optional relax break (inserts a 5m ☕ break after >=25m cumulative work)
ttimer --pomo --break --goal "Task A (15m); Task B (15m); Task C (25m)"
ttimer --pomo --break 5m
```

> **Note on `--pomo` and breaks:** `--pomo` alone sets the default `25m` duration (when no duration is passed), enables the `🍅` icon, and applies the coral `#ff6b6b` accent. It does **not** automatically chain a break unless `--break [duration]` (default `5m`) or `TTIMER_BREAK` is also provided.

### 2. Wrapped Command Supervisor
```bash
# Run mouser.sh with a 30-minute timeout and 🐭 icon
TTIMER_ICON=mouse ttimer 30m ./mouser.sh

# With kill-ladder: send SIGTERM at 5s, SIGKILL after 1s grace
ttimer -k 1s 5s ./my-script.sh

# Disable timeout (0): runs child indefinitely until exit
ttimer 0 ./long-job.sh
```

## Interactive Keybindings

On a TTY, `ttimer` disables `ICANON` and `ECHO` while keeping `ISIG` enabled so `Ctrl+C` delivers `SIGINT` immediately:

| Key | Action |
| :--- | :--- |
| `↑` / `k` / `+` | Add dynamic step to remaining time |
| `↓` / `j` / `-` | Subtract dynamic step from remaining time (`1s` floor) |
| `Space` | Pause / resume timer (freezes deadline; resume shifts deadline forward; sends `SIGSTOP`/`SIGCONT` to supervised child) |
| `r` | Reset active timer to original duration and clear elapsed time |
| `a` | Open inline achievement note prompt (`Enter` saves, `Esc` cancels) |
| `g` | Add a new goal inline (`e.g. Write tests (10m)`, `Enter` appends to queue, `Esc` cancels) |
| `e` | Rename the active task inline (`Enter` saves, `Esc` cancels) |
| `1`–`9` / `Tab` | Switch between tasks without closing them, preserving remaining time (`Shift+Tab` previous) |
| `→` / `←` | Close active task and advance (`→`) or reopen a closed task (`←`) |
| `?` | Toggle compact keybindings help row under the bar |
| `q` | Print `× stopped`, restore terminal, and exit `130` (terminates supervised child) |
| `Ctrl+C` | Clear line, restore terminal, and exit `130` (`SIGINT`) |

### Adaptive `↑` / `↓` Step Bands
Steps are chosen from the active timer's current total (`elapsed + remaining`):

| Current Total | Step |
| :--- | :--- |
| `< 1m` | `5s` |
| `< 15m` | `1m` |
| `< 90m` | `5m` |
| `< 12h` | `30m` |
| `≥ 12h` | `1h` |

### Achievement Logging (`a`)
Press `a` anytime while the timer is running (or paused) to type a short note inline. Pressing `Enter` commits the note as `✓ <note>` beneath the bar (multiple notes join with `·`). When the timer completes or exits, saved notes remain rendered in your terminal scrollback.

## Environment Variables & Built-In Icons

| Variable | Default | Description |
| :--- | :--- | :--- |
| `TTIMER_COLOR` | `#5eead4` (`#ff6b6b` in `--pomo`) | Primary bar color: `#rgb` / `#rrggbb` hex or `cyan`, `green`, `red`, `blue`, `amber`. |
| `TTIMER_WARN_PCT` | `5` | Remaining-time `%` warning threshold (`last 5%` turns bar/time red and appends `· speedup`). Set `0` to disable. |
| `TTIMER_WARN_COLOR` | `#ff6b6b` | Color used for bar, percentage, and remaining time in warning state. |
| `TTIMER_ICON` | `auto` | Left-side glyph preset or custom text/emoji (see presets below). |
| `TTIMER_BREAK` | _(unset)_ | Optional relax break duration (e.g. `5m`) inserted after `≥25m` of work. |

### Built-In `TTIMER_ICON` Values
- `auto`: selects `pomo` (`🍅`) when `--pomo` is passed, `mouse` (`🐭`) when wrapping a `*mouse*` command (e.g. `mouser.sh`), `cog` (`⚙`) for `*build*`/`*make*`/`*ci*`/`*test*`/`*compile*` commands, or `▶` otherwise.
- `pomo`: `🍅`
- `mouse`: `🐭` (animal mouse)
- `cog`: `⚙`
- `spinner`: animated braille spinner (`⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏`)
- `<custom>`: any single character or emoji (e.g. `TTIMER_ICON="🍺"` or `TTIMER_ICON="⚡"`)

## Non-TTY & Exit Codes

- **Standalone non-TTY** (piped stdin or stdout, e.g. `ttimer 5s | cat`): does not alter terminal mode, prints nothing, sleeps for the duration, and exits `0`.
- **Supervisor non-TTY** (piped/redirected): quiet `timeout` mode — inherits `stdin`/`stdout`/`stderr` directly with no progress bar, no termios changes, and no key interception.
- **Exit codes**: `0` normal completion, `124` supervisor timeout, `125` invalid CLI usage/duration, `126` command not executable, `127` command not found, `130` user quit (`q` / `SIGINT`), `137` killed via `-k` `SIGKILL` grace ladder, or exact child exit status (`0..255`).

## Zsh Prompt Tip (Gray `--flags`)

If you use [`zsh-syntax-highlighting`](https://github.com/zsh-users/zsh-syntax-highlighting) and want CLI flags like `--pomo` and `--goal` rendered in muted gray:

```zsh
# ~/.zshrc (after sourcing zsh-syntax-highlighting.zsh)
ZSH_HIGHLIGHT_STYLES[single-hyphen-option]='fg=244'
ZSH_HIGHLIGHT_STYLES[double-hyphen-option]='fg=244'
ZSH_HIGHLIGHT_STYLES[command]='fg=green'
```

## License
MIT

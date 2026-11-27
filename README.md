# ttimer

Fast, lightweight CLI tool written in Go to replace unix `timer` and provide robust process `timeout` management with an interactive inline progress bar.

## Features

- **Inline Rendering (Zero Fullscreen)**: Operates strictly in the active terminal line flow (`\r\033[K`) right where you typed it. Never clears the screen or enters alternate screen buffers (`\033[?1049h`). Scrollback and shell history remain 100% visible.
- **Dynamic Adaptive Scale**: Press `↑` or `↓` to adjust remaining time on-the-fly. Stepping adapts dynamically (seconds for short spans, minutes for 5–10m, 5m for ~1h, 30m for multi-hour sessions).
- **Process Supervisor**: Drop-in GNU `timeout` replacement (`ttimer 3h ./script.sh`). Inherits stdin/stdout/stderr directly without pty corruption.
- **Exact GNU Exit Codes**: `124` on timeout, `137` on `-k` `SIGKILL`, `125` on syntax errors, exact passthrough of child exit codes (`0..255`).
- **Monotonic Pause**: Press `Space` to freeze the countdown. Target deadline shifts forward automatically.
- **Pure Go & Multi-Arch**: Zero CGO (`CGO_ENABLED=0`), ultra-compact (~2MB), instant startup (<5ms).

## Installation

### Via Homebrew (Recommended)
```bash
brew tap augustgerro/tap
brew install ttimer
```

### From Source
```bash
git clone https://github.com/augustgerro/ttimer.git
cd ttimer
make install
```
Installs binary `ttimer` and symlink `t` to `~/.local/bin/`.

## Usage

### 1. Standalone Countdown Timer (Mode 1)
```bash
# 25-minute Pomodoro timer
ttimer 25m

# 3-hour timer (or using alias 't')
t 3h
```

**Interactive Controls**:
- `↑` / `k` / `+`: Increase time by dynamic step
- `↓` / `j` / `-`: Decrease time by dynamic step (clamped at 1s floor)
- `Space`: Pause / Resume timer
- `r`: Reset timer to original duration
- `q` / `Ctrl+C`: Quit timer

### 2. Wrapped Command Timeout (Mode 2)
```bash
# Run mouser.sh with a 3-hour timeout
ttimer 3h ./mouser.sh

# With kill-ladder: send SIGTERM at 5s, SIGKILL after 1s grace
ttimer -k 1s 5s ./my-script.sh
```

## License
MIT

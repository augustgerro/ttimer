package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/augustgerro/ttimer/internal/duration"
	"github.com/augustgerro/ttimer/internal/runner"
	"github.com/augustgerro/ttimer/internal/timer"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		printUsage()
		return 125
	}

	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		printUsage()
		return 0
	}

	var (
		killAfterStr string
		pomo         bool
		goalStr      string
		breakFlagSet bool
		breakStr     string
		seenDuration bool
		durStr       string
		cmdArgs      []string
	)

	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			if i+1 < len(args) {
				cmdArgs = args[i+1:]
			}
			break
		}

		if strings.HasPrefix(a, "-") && a != "-" {
			switch {
			case a == "-h" || a == "--help":
				printUsage()
				return 0
			case a == "-i" || a == "--interactive" || strings.HasPrefix(a, "-i=") || strings.HasPrefix(a, "--interactive="):
				continue
			case a == "-pomo" || a == "--pomo":
				pomo = true
				continue
			case a == "-break" || a == "--break":
				breakFlagSet = true
				breakStr = "5m"
				if i+1 < len(args) {
					if _, err := duration.Parse(args[i+1]); err == nil {
						hasMorePositional := i+2 < len(args) && !strings.HasPrefix(args[i+2], "-")
						if seenDuration || pomo || hasMorePositional {
							i++
							breakStr = args[i]
						}
					}
				}
				continue
			case strings.HasPrefix(a, "-break="):
				breakFlagSet = true
				breakStr = strings.TrimPrefix(a, "-break=")
				continue
			case strings.HasPrefix(a, "--break="):
				breakFlagSet = true
				breakStr = strings.TrimPrefix(a, "--break=")
				continue
			case a == "-k" || a == "--k":
				if i+1 >= len(args) {
					fmt.Fprintf(os.Stderr, "ttimer: flag %s requires a duration\n", a)
					return 125
				}
				i++
				killAfterStr = args[i]
				continue
			case strings.HasPrefix(a, "-k="):
				killAfterStr = strings.TrimPrefix(a, "-k=")
				continue
			case strings.HasPrefix(a, "--k="):
				killAfterStr = strings.TrimPrefix(a, "--k=")
				continue
			case a == "-goal" || a == "--goal":
				if i+1 >= len(args) {
					fmt.Fprintf(os.Stderr, "ttimer: flag %s requires a value\n", a)
					return 125
				}
				i++
				goalStr = args[i]
				continue
			case strings.HasPrefix(a, "-goal="):
				goalStr = strings.TrimPrefix(a, "-goal=")
				continue
			case strings.HasPrefix(a, "--goal="):
				goalStr = strings.TrimPrefix(a, "--goal=")
				continue
			default:
				fmt.Fprintf(os.Stderr, "ttimer: unknown flag: %s\n", a)
				return 125
			}
		}

		if !seenDuration {
			seenDuration = true
			durStr = a
		} else {
			cmdArgs = args[i:]
			break
		}
	}

	var parsedDur time.Duration
	if seenDuration {
		d, err := duration.Parse(durStr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ttimer: invalid duration: %v\n", err)
			return 125
		}
		parsedDur = d
	}

	var killAfter time.Duration
	if killAfterStr != "" {
		kDur, err := duration.Parse(killAfterStr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ttimer: invalid -k duration: %v\n", err)
			return 125
		}
		killAfter = kDur
	}

	var breakDur time.Duration
	if breakFlagSet {
		bDur, err := duration.Parse(breakStr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ttimer: invalid --break duration: %v\n", err)
			return 125
		}
		breakDur = bDur
	} else if envBreak := strings.TrimSpace(os.Getenv("TTIMER_BREAK")); envBreak != "" {
		if bDur, err := duration.Parse(envBreak); err == nil && bDur >= time.Second {
			breakDur = bDur
		}
	}

	// Mode 1: Standalone Countdown Timer
	if len(cmdArgs) == 0 {
		if killAfterStr != "" {
			fmt.Fprintf(os.Stderr, "ttimer: -k cannot be used without a command\n")
			return 125
		}

		if goalStr != "" {
			fallback := parsedDur
			if !seenDuration && pomo {
				fallback = 25 * time.Minute
			}
			goals, err := duration.ParseGoals(goalStr, fallback)
			if err != nil {
				fmt.Fprintf(os.Stderr, "ttimer: invalid --goal: %v\n", err)
				return 125
			}
			if breakDur >= time.Second {
				goals = duration.InsertBreaks(goals, breakDur, 25*time.Minute)
			}
			st := timer.StandaloneTimer{
				Pomo:  pomo,
				Goals: goals,
			}
			return st.Run()
		}

		if !seenDuration {
			if pomo {
				parsedDur = 25 * time.Minute
			} else {
				printUsage()
				return 125
			}
		}
		if parsedDur <= 0 {
			fmt.Fprintf(os.Stderr, "ttimer: standalone duration must be positive\n")
			return 125
		}
		if breakDur >= time.Second {
			title := "Timer"
			if pomo {
				title = "Pomodoro"
			}
			goals := duration.InsertBreaks([]duration.Goal{{Title: title, Duration: parsedDur}}, breakDur, 25*time.Minute)
			if len(goals) > 1 {
				st := timer.StandaloneTimer{
					Pomo:  pomo,
					Goals: goals,
				}
				return st.Run()
			}
		}
		st := timer.StandaloneTimer{
			InitialDuration: parsedDur,
			Pomo:            pomo,
		}
		return st.Run()
	}

	// Mode 2: Wrapped Command Supervisor
	if !seenDuration {
		fmt.Fprintf(os.Stderr, "ttimer: duration is required before command\n")
		return 125
	}

	sup := runner.Supervisor{
		Timeout:   parsedDur,
		KillAfter: killAfter,
		Command:   cmdArgs[0],
		Args:      cmdArgs[1:],
		Pomo:      pomo,
		Goal:      goalStr,
	}
	return sup.Run()
}

func printUsage() {
	fmt.Fprintf(os.Stderr, `ttimer - Visual Interactive Timer & Command Timeout

USAGE:
  ttimer [options] <duration>            # Mode 1: Standalone inline countdown timer
  ttimer --pomo [--goal "..."]           # Mode 1: Pomodoro (defaults to 25m) or goal queue
  ttimer [options] <duration> <cmd>...   # Mode 2: Run command with inline timeout bar

OPTIONS:
  -k <duration>   Send SIGKILL if command is still running after grace period
  --pomo          Pomodoro preset (defaults to 25m if no duration given)
  --goal <list>   Single goal or ';'-separated queue, e.g. "A (5m); B (10m)"
  --break [dur]   Insert a relax break (default 5m) after >=25m of work
  -i              Enable interactive progress bar (enabled by default on TTY)

ENVIRONMENT:
  TTIMER_COLOR       Bar color (#rrggbb or cyan|green|red|blue|amber, default #5eead4)
  TTIMER_WARN_PCT    Remaining %% warning threshold (default 5, 0 disables)
  TTIMER_WARN_COLOR  Warning bar/time color (default #ff6b6b)
  TTIMER_ICON        Icon preset (auto|pomo|mouse|cog|spinner|custom)
  TTIMER_BREAK       Auto-insert relax break duration (e.g. 5m) after >=25m work

EXAMPLES:
  ttimer 25m
  ttimer --pomo --break --goal "Fix auth race (5m); Landing page (20m); Feature (30m)"
  TTIMER_ICON=mouse ttimer 30m ./mouser.sh
  ttimer -k 1s 5s sleep 10

INTERACTIVE KEYS:
  ↑ / ↓           Adjust remaining time by dynamic step (1s floor)
  Space           Pause / resume timer (and SIGSTOP/SIGCONT supervised child)
  r               Reset active timer to original duration
  a               Log an achievement note inline
  g               Add a new goal inline (e.g. "Write tests (10m)")
  e               Rename active task inline
  1-9 / Tab       Switch task without closing it (Shift+Tab previous)
  → / ←           Close active task (→) / reopen closed task (←)
  ?               Toggle inline keybindings help
  q / Ctrl+C      Quit timer (and stop supervised command)
`)
}

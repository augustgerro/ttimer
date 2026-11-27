package main

import (
	"flag"
	"fmt"
	"os"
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

	// Filter out any standalone -i or --interactive flags in args
	filteredArgs := make([]string, 0, len(args))
	for _, a := range args {
		if a == "-i" || a == "--interactive" {
			continue
		}
		filteredArgs = append(filteredArgs, a)
	}

	if len(filteredArgs) == 0 {
		printUsage()
		return 125
	}

	fs := flag.NewFlagSet("ttimer", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	var killAfterStr string
	fs.StringVar(&killAfterStr, "k", "", "send SIGKILL if child still running after timeout + grace duration")

	var interactive bool
	fs.BoolVar(&interactive, "i", true, "enable interactive progress bar and controls")

	if err := fs.Parse(filteredArgs); err != nil {
		return 125
	}

	remainingArgs := fs.Args()
	if len(remainingArgs) == 0 {
		printUsage()
		return 125
	}

	durStr := remainingArgs[0]
	parsedDur, err := duration.Parse(durStr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ttimer: invalid duration: %v\n", err)
		return 125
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

	// Mode 1: Standalone Countdown Timer
	if len(remainingArgs) == 1 {
		if killAfterStr != "" {
			fmt.Fprintf(os.Stderr, "ttimer: -k cannot be used without a command\n")
			return 125
		}
		if parsedDur <= 0 {
			fmt.Fprintf(os.Stderr, "ttimer: standalone duration must be positive\n")
			return 125
		}
		st := timer.StandaloneTimer{
			InitialDuration: parsedDur,
		}
		return st.Run()
	}

	// Mode 2: Wrapped Command Supervisor (Always shows progress bar on TTY!)
	cmdName := remainingArgs[1]
	cmdArgs := remainingArgs[2:]

	sup := runner.Supervisor{
		Timeout:   parsedDur,
		KillAfter: killAfter,
		Command:   cmdName,
		Args:      cmdArgs,
	}
	return sup.Run()
}

func printUsage() {
	fmt.Fprintf(os.Stderr, `ttimer - Visual Interactive Timer & Command Timeout

USAGE:
  ttimer <duration>                  # Mode 1: Standalone inline countdown timer
  ttimer [options] <duration> <cmd>  # Mode 2: Run command with inline timeout progress bar

OPTIONS:
  -k <duration>   Send SIGKILL if command is still running after grace period
  -i              Enable interactive progress bar (enabled by default on TTY)

EXAMPLES:
  ttimer 25m                                # 25-minute Pomodoro timer
  ttimer 3h                                 # 3-hour timer
  ttimer 3h ./mouser.sh  # Run script with 3h interactive timeout bar
  ttimer -k 1s 5s sleep 10                  # 5s timeout, SIGKILL after 1s grace

INTERACTIVE KEYS (During both standalone and command timeout!):
  ↑ / + / k       Increase duration by dynamic step
  ↓ / - / j       Decrease duration by dynamic step (clamped at 1s floor)
  Space           Pause / resume timer (and pauses child command via SIGSTOP/SIGCONT)
  r               Reset timer to original duration
  q / Ctrl+C      Quit timer and kill command gracefully
`)
}

package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// Output modes.
//
// By default commands print plain lines, with light Lip Gloss color only when
// stdout is a terminal and NO_COLOR is not set. The Bubble Tea UI is opt-in
// with --tui (or tui: true / AIRECEPTIONIST_TUI). If it is requested but stdout
// is not a terminal, a warning is printed and plain output is used. The mode
// never changes exit codes or the text of result lines.

func stdoutIsTTY() bool {
	return term.IsTerminal(int(os.Stdout.Fd()))
}

func colorEnabled() bool {
	if _, ok := os.LookupEnv("NO_COLOR"); ok {
		return false
	}
	if os.Getenv("TERM") == "dumb" {
		return false
	}
	return stdoutIsTTY()
}

type palette struct{ on bool }

func (p palette) paint(style lipgloss.Style, s string) string {
	if !p.on {
		return s
	}
	return style.Render(s)
}

var (
	stylePass = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	styleFail = lipgloss.NewStyle().Foreground(lipgloss.Color("1")).Bold(true)
	styleWarn = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	styleDim  = lipgloss.NewStyle().Faint(true)
	styleHead = lipgloss.NewStyle().Bold(true)
)

// tuiRequested resolves --tui with flags > env/.env > file > default false.
func tuiRequested(cmd *cobra.Command) bool {
	if cmd == nil {
		return false
	}
	return boolean(cmd.Root().PersistentFlags(), setTUI, false)
}

// useTUI reports whether the Bubble Tea UI should run for this command.
func useTUI(cmd *cobra.Command) bool {
	if !tuiRequested(cmd) {
		return false
	}
	if !stdoutIsTTY() {
		fmt.Fprintln(os.Stderr, "warning: --tui requested but stdout is not a terminal; using plain output")
		return false
	}
	return true
}

func colorize(line string, ok bool) string {
	p := palette{colorEnabled()}
	if ok {
		if strings.HasPrefix(line, "PASS") || strings.HasPrefix(line, "OK") {
			return p.paint(stylePass, line[:4]) + line[4:]
		}
		return line
	}
	if strings.HasPrefix(line, "FAIL") {
		return p.paint(styleFail, line[:4]) + line[4:]
	}
	return line
}

// printConfigCheck prints config check results. Plain text is identical to the
// pre-Cobra output; color is added only on a terminal.
func printConfigCheck(cmd *cobra.Command, results []checkResult) {
	if useTUI(cmd) {
		if err := runResultProgram("Config check", configCheckLines(results, true)); err == nil {
			printConfigFailures(results)
			return
		}
	}
	p := palette{colorEnabled()}
	for _, r := range results {
		if r.err != nil {
			fmt.Fprintf(os.Stderr, "%s %s: %v\n", p.paint(styleFail, "FAIL"), r.path, r.err)
			continue
		}
		fmt.Printf("%s %s (%s)\n", p.paint(stylePass, "OK  "), r.path, r.name)
		for _, w := range r.warnings {
			fmt.Printf("     %s %s\n", p.paint(styleWarn, "warning:"), w)
		}
	}
}

func printConfigFailures(results []checkResult) {
	for _, r := range results {
		if r.err != nil {
			fmt.Fprintf(os.Stderr, "FAIL %s: %v\n", r.path, r.err)
		}
	}
}

func configCheckLines(results []checkResult, styled bool) []string {
	_, noColor := os.LookupEnv("NO_COLOR")
	p := palette{styled && !noColor}
	var lines []string
	for _, r := range results {
		if r.err != nil {
			lines = append(lines, fmt.Sprintf("%s %s: %v", p.paint(styleFail, "FAIL"), r.path, r.err))
			continue
		}
		lines = append(lines, fmt.Sprintf("%s %s (%s)", p.paint(stylePass, "OK  "), r.path, r.name))
		for _, w := range r.warnings {
			lines = append(lines, fmt.Sprintf("     %s %s", p.paint(styleWarn, "warning:"), w))
		}
	}
	return lines
}

// printDemoOutcome prints one scenario result in plain mode.
func printDemoOutcome(o demoOutcome, verbose bool) {
	fmt.Println(colorize(o.line(), o.err == nil))
	for _, d := range o.details() {
		fmt.Println(d)
	}
}

// runDemoScenariosTUI runs the scenarios under a Bubble Tea progress view.
func runDemoScenariosTUI(todo []scenario, base string, verbose bool) (int, error) {
	m := newDemoModel(todo, verbose)
	prog := tea.NewProgram(m, tea.WithInput(nil))
	go func() {
		failed := 0
		for _, sc := range todo {
			prog.Send(demoStartMsg{sc.name})
			t0 := time.Now()
			res, err := runScenario(sc, base, false)
			if err != nil {
				failed++
			}
			prog.Send(demoDoneMsg{demoOutcome{name: sc.name, res: res, err: err, elapsed: time.Since(t0)}})
		}
		prog.Send(demoAllDoneMsg{failed})
	}()
	final, err := prog.Run()
	if err != nil {
		return 0, err
	}
	fm := final.(demoModel)
	if verbose {
		for _, o := range fm.outcomes {
			if o.res != nil {
				for _, t := range o.res.toolOuts {
					fmt.Printf("  %s\n", t)
				}
			}
		}
	}
	return fm.failed, nil
}

type demoStartMsg struct{ name string }
type demoDoneMsg struct{ o demoOutcome }
type demoAllDoneMsg struct{ failed int }

type demoModel struct {
	todo     []scenario
	verbose  bool
	spin     spinner.Model
	state    map[string]string // pending, running, done
	outcomes []demoOutcome
	current  string
	failed   int
	done     bool
}

func newDemoModel(todo []scenario, verbose bool) demoModel {
	sp := spinner.New()
	sp.Spinner = spinner.Dot
	st := map[string]string{}
	for _, sc := range todo {
		st[sc.name] = "pending"
	}
	return demoModel{todo: todo, verbose: verbose, spin: sp, state: st}
}

func (m demoModel) Init() tea.Cmd { return m.spin.Tick }

func (m demoModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case demoStartMsg:
		m.state[msg.name] = "running"
		m.current = msg.name
	case demoDoneMsg:
		m.state[msg.o.name] = "done"
		m.outcomes = append(m.outcomes, msg.o)
	case demoAllDoneMsg:
		m.failed = msg.failed
		m.done = true
		return m, tea.Quit
	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
	}
	var cmd tea.Cmd
	m.spin, cmd = m.spin.Update(msg)
	return m, cmd
}

func (m demoModel) View() string {
	_, noColor := os.LookupEnv("NO_COLOR")
	p := palette{!noColor}
	var b strings.Builder
	b.WriteString(p.paint(styleHead, "aireceptionist demo") + "\n")
	byName := map[string]demoOutcome{}
	for _, o := range m.outcomes {
		byName[o.name] = o
	}
	for _, sc := range m.todo {
		switch m.state[sc.name] {
		case "done":
			o := byName[sc.name]
			b.WriteString(colorizeTUI(o.line(), o.err == nil, p) + p.paint(styleDim, fmt.Sprintf("  (%.1fs)", o.elapsed.Seconds())) + "\n")
			for _, d := range o.details() {
				b.WriteString(d + "\n")
			}
		case "running":
			b.WriteString(m.spin.View() + " " + sc.name + "\n")
		default:
			b.WriteString(p.paint(styleDim, "  · "+sc.name) + "\n")
		}
	}
	if m.done {
		summary := fmt.Sprintf("%d scenario(s), %d failed", len(m.todo), m.failed)
		if m.failed > 0 {
			summary = p.paint(styleFail, summary)
		} else {
			summary = p.paint(stylePass, summary)
		}
		b.WriteString(summary + "\n")
	}
	return b.String()
}

func colorizeTUI(line string, ok bool, p palette) string {
	if len(line) < 4 {
		return line
	}
	st := stylePass
	if !ok {
		st = styleFail
	}
	return p.paint(st, line[:4]) + line[4:]
}

// resultModel shows a finished list of lines in a Bubble Tea view.
type resultModel struct {
	title string
	lines []string
}

func (m resultModel) Init() tea.Cmd { return tea.Quit }
func (m resultModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	return m, tea.Quit
}
func (m resultModel) View() string {
	_, noColor := os.LookupEnv("NO_COLOR")
	p := palette{!noColor}
	return p.paint(styleHead, m.title) + "\n" + strings.Join(m.lines, "\n") + "\n"
}

func runResultProgram(title string, lines []string) error {
	_, err := tea.NewProgram(resultModel{title, lines}, tea.WithInput(nil)).Run()
	return err
}

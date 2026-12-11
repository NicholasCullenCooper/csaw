package output

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

var (
	// Semantic colors
	colorInfo    = lipgloss.Color("12") // blue
	colorSuccess = lipgloss.Color("10") // green
	colorWarn    = lipgloss.Color("11") // yellow
	colorError   = lipgloss.Color("9")  // red
	colorMuted   = lipgloss.Color("8")  // gray
	colorAccent  = lipgloss.Color("14") // cyan

	// Text styles
	infoStyle    = lipgloss.NewStyle().Foreground(colorInfo)
	successStyle = lipgloss.NewStyle().Foreground(colorSuccess)
	warnStyle    = lipgloss.NewStyle().Foreground(colorWarn)
	errorStyle   = lipgloss.NewStyle().Foreground(colorError)
	mutedStyle   = lipgloss.NewStyle().Foreground(colorMuted)
	accentStyle  = lipgloss.NewStyle().Foreground(colorAccent)
	boldStyle    = lipgloss.NewStyle().Bold(true)
	labelStyle   = lipgloss.NewStyle().Foreground(colorMuted).Width(14)

	// Symbols
	SymbolOK   = successStyle.Render("✔")
	SymbolWarn = warnStyle.Render("!")
	SymbolErr  = errorStyle.Render("✖")
	SymbolDot  = mutedStyle.Render("·")
	SymbolArr  = mutedStyle.Render("→")
)

// sink, when set, receives every line this package would print, in place
// of standard output. A command asked for JSON sets it, so that what it
// would have said to a person goes into the one document it prints.
var sink func(level string, text string)

// Levels a captured line can have.
const (
	LevelInfo  = "info"
	LevelOK    = "ok"
	LevelWarn  = "warn"
	LevelError = "error"
	LevelText  = "text"
)

// Capture sends every line to fn instead of printing it, until it is
// called again with nil.
func Capture(fn func(level string, text string)) {
	sink = fn
}

// Capturing reports whether lines are being captured.
func Capturing() bool {
	return sink != nil
}

func emit(level string, plain string, styled string) {
	if sink != nil {
		sink(level, plain)
		return
	}
	fmt.Println(styled)
}

func Infof(format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	emit(LevelInfo, text, infoStyle.Render(text))
}

func Successf(format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	emit(LevelOK, text, fmt.Sprintf("%s %s", SymbolOK, text))
}

func Warnf(format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	emit(LevelWarn, text, fmt.Sprintf("%s %s", SymbolWarn, warnStyle.Render(text)))
}

func Errorf(format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	emit(LevelError, text, fmt.Sprintf("%s %s", SymbolErr, errorStyle.Render(text)))
}

// Header prints a bold section header.
func Header(text string) {
	emit(LevelText, text, boldStyle.Render(text))
}

// Label prints a key-value pair with aligned labels.
func Label(key, value string) {
	emit(LevelText, key+" "+value, fmt.Sprintf("%s %s", labelStyle.Render(key), value))
}

// Muted prints dimmed secondary text.
func Muted(text string) {
	emit(LevelText, text, mutedStyle.Render(text))
}

// Accent returns text in the accent color (for highlighting names, paths).
func Accent(text string) string {
	return accentStyle.Render(text)
}

// Bold returns bolded text.
func Bold(text string) string {
	return boldStyle.Render(text)
}

// Success returns green text.
func Success(text string) string {
	return successStyle.Render(text)
}

// Warn returns yellow text.
func Warn(text string) string {
	return warnStyle.Render(text)
}

// Faint returns muted text.
func Faint(text string) string {
	return mutedStyle.Render(text)
}

// Divider prints a horizontal rule.
func Divider() {
	if sink != nil {
		return
	}
	fmt.Println(mutedStyle.Render(strings.Repeat("─", 50)))
}

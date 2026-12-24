package tui

import "github.com/charmbracelet/lipgloss"

// Palette for the default "axolotl" theme.
var (
	pink      = lipgloss.Color("#ff71a3") // axolotl pink
	pinkDim   = lipgloss.Color("#c9577e")
	violet    = lipgloss.Color("#b46bff") // axolotl purple (mascot)
	violetDim = lipgloss.Color("#9a72d6")
	teal      = lipgloss.Color("#39c2b1")
	green     = lipgloss.Color("#7fd961")
	amber     = lipgloss.Color("#e8b95c")
	red       = lipgloss.Color("#f0605d")
	fg        = lipgloss.Color("#e8e3e0")
	fgDim     = lipgloss.Color("#9b938f")
	fgFaint   = lipgloss.Color("#5f5854")
	bgSubtle  = lipgloss.Color("#2a2426")
	bgPrompt  = lipgloss.Color("#33282b")
	borderCol = lipgloss.Color("#4a3d40")

	StylePrompt = lipgloss.NewStyle().Foreground(pink).Bold(true)
	axolBody    = lipgloss.NewStyle().Foreground(violetDim)
	axolFin     = lipgloss.NewStyle().Foreground(violet).Bold(true)
	thinkHead   = lipgloss.NewStyle().Foreground(violet).Bold(true).Italic(true)
	thinkStyle  = lipgloss.NewStyle().Foreground(violetDim).Italic(true)
	StyleUser   = lipgloss.NewStyle().Foreground(fg)
	mentionChip = lipgloss.NewStyle().Foreground(violet).Bold(true)
	// selectStyle paints mouse-selected transcript cells (terminal inverse).
	selectStyle    = lipgloss.NewStyle().Reverse(true)
	StyleInfo      = lipgloss.NewStyle().Foreground(teal)
	StyleWarn      = lipgloss.NewStyle().Foreground(amber)
	StyleErr       = lipgloss.NewStyle().Foreground(red)
	StyleDim       = lipgloss.NewStyle().Foreground(fgDim)
	StyleFaint     = lipgloss.NewStyle().Foreground(fgFaint)
	StyleToolName  = lipgloss.NewStyle().Foreground(pink).Bold(true)
	StyleToolOK    = lipgloss.NewStyle().Foreground(green)
	StyleSubtleBox = lipgloss.NewStyle().
			Foreground(fgDim).
			Background(bgSubtle).
			Padding(0, 1).
			Border(lipgloss.RoundedBorder()).
			BorderForeground(borderCol)
	StyleMode = map[string]lipgloss.Style{
		"manual":       lipgloss.NewStyle().Foreground(teal).Bold(true),
		"accept_edits": lipgloss.NewStyle().Foreground(green).Bold(true),
		"plan":         lipgloss.NewStyle().Foreground(amber).Bold(true),
		"yolo":         lipgloss.NewStyle().Foreground(red).Bold(true),
	}
)

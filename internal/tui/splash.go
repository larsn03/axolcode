package tui

import (
	"fmt"
	"math/rand"
	"strings"

	"github.com/larsn03/axolcode/internal/config"
)

// axolotl is the splash mascot — a pink amphibian with external gills.
const axolotlArt = `
              .-""""-.
         .-"" |  @ @  ""-..        .-.
        /     '._  _  _.  ""--...-""  ""-.
       |   .-""" -------  ""--.  .-"""-.  \
        \ /   ___________      ""       \  |
         |  /           \    o    o      | |
         \_/   __   __   \    '-'       /  /
          \   /  \_/  \   '----------""  /
           |  \__/ \__/  /           .-"
            \  ______   /    .-------"
             |"""""""|  |   /
             |_______|  '--'
            /   |   \   /
           '----'----'-'
          gills out · code in
`

var axolotlTips = []string{
	"Regenerating what last week's code was.",
	"/skill:<name> loads a skill bundle.",
	"AGENTS.md holds durable instructions — global and per project.",
	"Ctrl+C quits, ESC interrupts the current turn.",
	"SSH mode: same tools, remote files. Try axol --ssh user@host.",
	"web_search uses your own SearXNG. No trackers.",
	"/context shows where your context window went.",
	"/resume brings old sessions back to life.",
	"Plan mode: read-only, thinking-first.",
	"Local models welcome: point a provider at Ollama or llama.cpp.",
}

// Splash renders the startup banner.
func Splash(cfg *config.Config, width int) string {
	lines := strings.Split(strings.TrimRight(axolotlArt, "\n"), "\n")
	tip := tips[seededRandIntn(len(tips))]
	words := fmt.Sprintf("AxolCode %s — a terminal agent that grows things back", Version)
	var sb strings.Builder
	for _, l := range lines {
		sb.WriteString(StylePrompt.Render(l))
		sb.WriteString("\n")
	}
	sb.WriteString(StyleInfo.Render(words))
	sb.WriteString("  ")
	sb.WriteString(StyleFaint.Render("· " + tip))
	_ = width
	_ = seededRandIntn
	return sb.String()
}

var tips = axolotlTips

var seededRandIntn = rand.Intn

// StatusLine renders a rotating idle encouragement.
func IdleLine() string {
	return StyleFaint.Render("… the axolotl waits, utterly calm")
}

var _ = fmt.Sprint

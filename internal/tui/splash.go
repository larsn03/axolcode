package tui

import (
	"fmt"
	"math/rand"
	"strings"

	"github.com/larsn03/axolcode/internal/config"
)

// axolotlArt is the splash mascot: a pink axolotl seen from the front, six
// feathery external gills fanning out beside the head, tail curling to the
// right. Filled cells render in soft pink, feature cells (eyes, mouth, tail)
// in bold pink.
const axolotlArt = `
  .,,,                                                    ,,,.
   ,,,.                                                  .,,,
  ,,,,,.                                                .,,,,,
  .,,,,,,                                              ,,,,,,.
    ,.,,,,,               .,,,,,,,,,,.               ,,,,,.,
..  ,,,,,,,,,.       .,,,,,,,,,,,,,,,,,,,,.       .,,,,,,,,,  ..
,,,       ,,,,,,   ,,,,,,,,,,,,,,,,,,,,,,,,,,   ,,,,,,       ,,,
,,,,,       .,,, ,,,,,,,,,,,,,,,,,,,,,,,,,,,,,. ,,,.       ,,,,,
 ,,,,,.         ,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,,         .,,,,,
 ,,,,,,,,,..   ,,,,,,,,,:::,,,,,,,,,,:c,,,,,,,,,,   ..,,,,,,,,,
      ,,,,,,,,,,,,,,,,,XXXcX,,,,,,,:XXcX:,,,,,,,,,,,,,,,,,
           ...,,,,,,,,,XXXXX,,,,,,,cXXXXc,,,,,,,,,...
              ,,,,,,,,,,::,.........,cc,,,,,,,,,,,
     .,,  ..,,,,,,,,,,,.............,:.,,,,,,,,,,,,,..  ,,.
  .,,,,,,,,,,,,,,,,,,..,XXo,.....,cXXX,.,,,,,,,,,,,,,,,,,,,,,.
  .,,,,,,,.   .,,,,,....:oXXoXXXoXXXc....,,,,,,,,::::,,,,,,,,.
,,,,,.         ,,,,,,....................,,,,,,,::::::::, .,,,,,
,,,,            .,,,,,.................,,,,,,,,.::::::::::  ,,,,
.,.               ,,,,,,.............,,,,,,,,, ,:::::::::::  .,.
                    ,,,,,,,,,,,,,,,,,,,,,,,,      .,,::::::
                       .,,,,,,,,,,,,,,,,.              ,:::
                             ......                      ,:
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
	"Tab completes slash commands while you type.",
}

// renderArt paints the mascot: feature cells bold pink, body cells pink.
func renderArt() string {
	features := "Xco#:;|+*"
	var sb strings.Builder
	for _, line := range strings.Split(strings.Trim(axolotlArt, "\n"), "\n") {
		for _, r := range line {
			switch {
			case strings.ContainsRune(features, r):
				sb.WriteString(StylePrompt.Render(string(r)))
			case r == '.' || r == ',' || r == '·':
				sb.WriteString(axolBody.Render(string(r)))
			default:
				sb.WriteRune(r)
			}
		}
		sb.WriteString("\n")
	}
	return strings.TrimRight(sb.String(), "\n")
}

// Splash renders the startup banner.
func Splash(cfg *config.Config, width int) string {
	_ = cfg
	_ = width
	tip := tips[seededRandIntn(len(tips))]
	var sb strings.Builder
	sb.WriteString(renderArt())
	sb.WriteString("\n")
	sb.WriteString(StylePrompt.Render("gills out · code in"))
	sb.WriteString("\n")
	sb.WriteString(StyleInfo.Render(fmt.Sprintf("AxolCode %s — a terminal agent that grows things back", Version)))
	sb.WriteString("  ")
	sb.WriteString(StyleFaint.Render("· " + tip))
	return sb.String()
}

var tips = axolotlTips

var seededRandIntn = rand.Intn

// StatusLine renders a rotating idle encouragement.
func IdleLine() string {
	return StyleFaint.Render("… the axolotl waits, utterly calm")
}

package viz

import (
	"strings"
	"testing"

	"github.com/maxghenis/openmessage/internal/story"
)

func TestChartsCreditPerson1AndPhrasesGetColors(t *testing.T) {
	stats := &story.Stats{
		TotalMessages: 30,
		SenderSplit:   map[string]int{"me": 10, "Ann": 20},
		Yearly:        []story.YearStats{{Year: "2026", BySender: map[string]int{"me": 10, "Ann": 20}}},
		TopPhrases:    []story.PhraseCount{{Phrase: "see you", Count: 4, BySender: map[string]int{"me": 4}}},
	}
	data := buildTemplateData(stats, nil, VizConfig{Person1: "Zed", Person2: "Ann"})
	if !strings.HasPrefix(data.MonthlySeries1JSON, "[10,") || !strings.HasPrefix(data.MonthlySeries2JSON, "[20,") {
		t.Errorf("series = %s / %s", data.MonthlySeries1JSON, data.MonthlySeries2JSON)
	}
	if data.SenderLabelsJSON != `["Zed","Ann"]` || data.SenderValuesJSON != "[10,20]" {
		t.Errorf("split = %s %s", data.SenderLabelsJSON, data.SenderValuesJSON)
	}
	if got := phraseColor(map[string]int{"Zed": 4}, "Zed", "#ff0000", "#0000ff"); got != "rgb(255, 0, 0)" {
		t.Errorf("phraseColor = %s", got)
	}
}

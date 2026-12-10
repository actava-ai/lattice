package campaign

import (
	"testing"
	"time"

	"github.com/actava-ai/lattice/internal/pool"
)

func TestFoldFeedListsARepeatOnce(t *testing.T) {
	now := time.Now()
	tests := []struct {
		name string
		feed []pool.Discovery
		want int
	}{
		{"same unit repeats a headline", []pool.Discovery{
			{ID: "1", Campaign: "c", Unit: "a", Agent: "c-a-1", Headline: "h", At: now},
			{ID: "2", Campaign: "c", Unit: "a", Agent: "c-a-1", Headline: "h", At: now.Add(time.Minute)},
		}, 1},
		{"two pool agents with one headline", []pool.Discovery{
			{ID: "1", Agent: "w1", Headline: "h", At: now},
			{ID: "2", Agent: "w2", Headline: "h", At: now.Add(time.Minute)},
		}, 2},
		{"one pool agent repeats", []pool.Discovery{
			{ID: "1", Agent: "w1", Headline: "h", At: now},
			{ID: "2", Agent: "w1", Headline: "h", At: now.Add(time.Minute)},
		}, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := FoldFeed(&State{}, tc.feed); len(got) != tc.want {
				t.Errorf("got %d findings, want %d: %+v", len(got), tc.want, got)
			}
		})
	}
}

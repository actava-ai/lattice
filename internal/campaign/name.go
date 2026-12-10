package campaign

import "fmt"

// MaxName is the longest short name a campaign may have: it fits the
// dashboard's smallest tile.
const MaxName = 16

// parseName checks [campaign] name, the short name the grid's dashboard
// shows in place of the id: lowercase letters, digits and "-",
// up to MaxName characters. "" is no name.
func parseName(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	if len(raw) > MaxName {
		return "", fmt.Errorf("campaign: name %q is %d characters: at most %d", raw, len(raw), MaxName)
	}
	for _, r := range raw {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return "", fmt.Errorf("campaign: name %q: use lowercase letters, digits and -, like \"lr-sweep\"", raw)
		}
	}
	return raw, nil
}

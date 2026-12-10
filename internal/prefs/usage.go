package prefs

import "github.com/actava-ai/lattice/internal/conf"

// UsageSection is the raw [usage] section; package
// usage parses it, so its defaults live beside the code that uses them.
func (p *Prefs) UsageSection() map[string]conf.Value {
	if p == nil {
		return nil
	}
	return p.usage
}

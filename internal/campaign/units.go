package campaign

// The unit file: what a worker pod's `lattice pod board` needs to
// fold findings as the laptop does. One writer, the laptop; the runner
// hands the pool its bytes with each sync.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/actava-ai/lattice/internal/findings"
)

// UnitsJSON is st's runs/<id>/units.json: each unit's latest attempt and
// whether it ended done. Keys are sorted, so equal states give equal bytes.
func UnitsJSON(st *State) ([]byte, error) {
	b, err := json.Marshal(FoldUnits(st))
	if err != nil {
		return nil, fmt.Errorf("units: %w", err)
	}
	return b, nil
}

// ReadUnits reads a units.json; a missing file is an empty map.
func ReadUnits(path string) (map[string]findings.Unit, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]findings.Unit{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("units: %w", err)
	}
	units := map[string]findings.Unit{}
	if err := json.Unmarshal(b, &units); err != nil {
		return nil, fmt.Errorf("units %s: %w", path, err)
	}
	return units, nil
}

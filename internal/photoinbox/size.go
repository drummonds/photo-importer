package photoinbox

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// Size is the sum of the sizes of the files beneath the folder at path on
// the host. Synology's @eaDir metadata and #recycle are left out. On a large
// folder this takes tens of seconds.
func (h Host) Size(ctx context.Context, path string) (int64, error) {
	script := "cd -- " + quote(path) + ` && find . \( -name '` + eaDir + `' -o -name '` + recycle +
		`' \) -prune -o -type f -printf '%s\n' | awk '{s+=$1} END {printf "%.0f\n", s}'`
	out, err := h.Run(ctx, script, nil)
	if err != nil {
		return 0, fmt.Errorf("measure %s: %w", path, err)
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("measure %s: unexpected output %q", path, out)
	}
	return n, nil
}

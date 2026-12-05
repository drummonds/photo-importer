package photoinbox

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

// Index is the library index: the SHA-1 hashes, in lower-case hex, of the
// files PhotoPrism has indexed in the PhotoLibrary.
type Index map[string]struct{}

// Has reports whether a file with this SHA-1 (lower-case hex) is indexed.
func (i Index) Has(sha1 string) bool { _, ok := i[sha1]; return ok }

var sha1Word = regexp.MustCompile(`\b[0-9a-fA-F]{40}\b`)

// Index runs the index command on the host, in the PhotoInbox, and takes
// every 40-digit hex word it prints as the SHA-1 of an indexed file. Output
// with no hash at all is an error: it means the command is not listing the
// library.
func (in Inbox) Index(ctx context.Context, command string) (Index, error) {
	out, err := in.Host.Run(ctx, in.cd()+command, nil)
	if err != nil {
		return nil, fmt.Errorf("index command on %s: %w", in, err)
	}
	idx := Index{}
	for _, h := range sha1Word.FindAllString(string(out), -1) {
		idx[strings.ToLower(h)] = struct{}{}
	}
	if len(idx) == 0 {
		return nil, fmt.Errorf("index command on %s printed no SHA-1 hashes", in)
	}
	return idx, nil
}

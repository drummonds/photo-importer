package photoinbox

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"regexp"
	"strings"
)

// Index is the library index: for the SHA-1 (lower-case hex) of each file
// PhotoPrism has indexed in the PhotoLibrary, the file's path below the
// library, or "" when the listing did not give one.
type Index map[string]string

// Has reports whether a file with this SHA-1 (lower-case hex) is indexed.
func (i Index) Has(sha1 string) bool { _, ok := i[sha1]; return ok }

// Path is the library path of the file with this SHA-1, "" if unknown.
func (i Index) Path(sha1 string) string { return i[sha1] }

var sha1Word = regexp.MustCompile(`\b[0-9a-fA-F]{40}\b`)

// Index runs the index command on the host, in the PhotoInbox, and takes
// every 40-digit hex word it prints as the SHA-1 of an indexed file. A line
// in PhotoPrism's form "path;mime type;size;SHA-1" also gives the file's
// library path. Output with no hash at all is an error: it means the command
// is not listing the library.
func (in Inbox) Index(ctx context.Context, command string) (Index, error) {
	out, err := in.Host.Run(ctx, in.cd()+command, nil)
	if err != nil {
		return nil, fmt.Errorf("index command on %s: %w", in, err)
	}
	idx := Index{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := sc.Text()
		fields := strings.Split(line, ";")
		last := strings.TrimSpace(fields[len(fields)-1])
		if len(fields) >= 4 && sha1Word.FindString(last) == last && last != "" {
			idx[strings.ToLower(last)] = strings.Join(fields[:len(fields)-3], ";")
			continue
		}
		for _, h := range sha1Word.FindAllString(line, -1) {
			if h = strings.ToLower(h); idx[h] == "" {
				idx[h] = ""
			}
		}
	}
	if len(idx) == 0 {
		return nil, fmt.Errorf("index command on %s printed no SHA-1 hashes", in)
	}
	return idx, nil
}

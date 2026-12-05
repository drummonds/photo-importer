// Package favicon is photo-importer's browser-tab icon: a person, head and
// shoulders.
package favicon

import "net/http"

// Link is the element a page puts in its head to use the icon.
const Link = `<link rel="icon" href="/favicon.svg" type="image/svg+xml">`

const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">
<title>Person</title>
<rect width="64" height="64" rx="12" fill="#3273dc"/>
<circle cx="32" cy="24" r="12" fill="#fff"/>
<path d="M10 58c0-13 9.5-21 22-21s22 8 22 21z" fill="#fff"/>
</svg>
`

// Register serves the icon on mux at /favicon.svg, and at /favicon.ico for
// browsers that ask there unprompted.
func Register(mux *http.ServeMux) {
	serve := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", "max-age=86400")
		_, _ = w.Write([]byte(svg))
	}
	mux.HandleFunc("GET /favicon.svg", serve)
	mux.HandleFunc("GET /favicon.ico", serve)
}

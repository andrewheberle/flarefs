package oauth

import (
	"bytes"
	"crypto/rand"
	_ "embed" // the brand's SVGs
	"encoding/base64"
	"html/template"
	"net/http"
)

// The brand's favicon and lockups, from docs/brand/, which a test keeps these
// copies equal to: the go:embed directive can't reach outside the module.
var (
	//go:embed brand/favicon.svg
	favicon []byte
	//go:embed brand/flarefs-horizontal.svg
	lockup []byte
	//go:embed brand/flarefs-horizontal-reversed-transparent.svg
	lockupReversed []byte
)

// page is the loopback address's page, branded as the Worker's sign-in
// pages are (server/src/pages.ts), and as strict: no script, nothing
// fetched, no framing. It follows the browser's light or dark setting, with
// the dark colours from docs/brand/INTERFACE.md. The light ones are the
// page's own until it gets the new look (#879). The logo is one image with
// one name, so a screen reader says it once.
var page = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="referrer" content="no-referrer">
<title>{{.Title}} · FlareFS</title>
<link rel="icon" type="image/svg+xml" href="{{.Favicon}}">
<style nonce="{{.Nonce}}">
:root{color-scheme:light dark;--page:#f4f5f7;--raised:#fff;--ink:#16233B}
@media (prefers-color-scheme:dark){:root{--page:#0f1829;--raised:#18243c;--ink:#eef2f9}}
body{margin:0;background:var(--page);color:var(--ink);font-family:"Noto Sans",system-ui,-apple-system,"Segoe UI",sans-serif;line-height:1.5}
main{max-width:32rem;margin:4rem auto;padding:2rem;background:var(--raised);border-radius:12px;box-shadow:0 1px 3px rgba(22,35,59,.15)}
.logo{display:block;width:180px;margin:0 0 2rem}
.logo img{width:100%}
h1{font-size:1.35rem;margin:0 0 1rem}
</style>
</head>
<body>
<main>
<div class="logo"><picture><source media="(prefers-color-scheme: dark)" srcset="{{.LockupReversed}}"><img src="{{.Lockup}}" alt="FlareFS"></picture></div>
<h1>{{.Title}}</h1>
<p>{{.Detail}}</p>
</main>
</body>
</html>
`))

// svgURI is one of the brand's SVGs as a data URI, so the page fetches nothing.
func svgURI(svg []byte) string {
	return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(svg)
}

// writePage answers with the page, saying title and detail.
func writePage(w http.ResponseWriter, status int, title, detail string) {
	n := make([]byte, 16)
	_, _ = rand.Read(n)
	nonce := base64.StdEncoding.EncodeToString(n)
	var b bytes.Buffer
	err := page.Execute(&b, struct {
		Title, Detail, Nonce string
		Favicon, Lockup      template.URL
		LockupReversed       template.Srcset
	}{
		Title:  title,
		Detail: detail,
		Nonce:  nonce,
		// All are the brand's own files, built in, so they're trusted.
		Favicon:        template.URL(svgURI(favicon)),           //nolint:gosec // a built-in file.
		Lockup:         template.URL(svgURI(lockup)),            //nolint:gosec // a built-in file.
		LockupReversed: template.Srcset(svgURI(lockupReversed)), //nolint:gosec // a built-in file.
	})
	if err != nil {
		http.Error(w, title, http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'nonce-"+nonce+"'; img-src data:; form-action 'none'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(b.Bytes())
}

package report

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"html/template"
)

// The page is one file that loads nothing. Its markup, its style and its
// script are written by hand, kept in assets/, and built into the binary.
//
// What a page shows comes from project files and sources, which other
// people write, so three things keep it from running anything they wrote:
//
//   - html/template escapes every piece of text for the place it is written
//     to: an element's text, an attribute, a title inside a drawing.
//   - No text from a project is ever put inside the script or the style.
//     Those two are the files in assets/, the same bytes on every page. The
//     script reads the page's own attributes and text, and writes text only.
//   - The page's Content-Security-Policy names that style and that script by
//     their hashes and allows nothing else: no other script, no style
//     attribute, no image, font, frame, form or connection. So even text
//     that got past the first two could not run or fetch anything.

//go:embed assets/page.html.tmpl
var pageHTML string

//go:embed assets/page.css
var pageCSS string

//go:embed assets/page.js
var pageJS string

var pageTemplate = template.Must(template.New("page").Parse(pageHTML))

// hashSource is how a Content-Security-Policy names a piece of inline
// script or style: by the SHA-256 of its text.
func hashSource(text string) string {
	sum := sha256.Sum256([]byte(text))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// ContentSecurityPolicy is the policy every page carries. It allows the
// page's own style and script and nothing else, from anywhere.
func ContentSecurityPolicy() string {
	return "default-src 'none'; style-src " + hashSource(pageCSS) + "; script-src " + hashSource(pageJS) + "; base-uri 'none'; form-action 'none'"
}

// Render writes a page out as one HTML document.
func Render(page Page) ([]byte, error) {
	var out bytes.Buffer
	err := pageTemplate.Execute(&out, struct {
		Page
		CSP string
		CSS template.CSS
		JS  template.JS
	}{
		Page: page,
		CSP:  ContentSecurityPolicy(),
		// The two files in assets/, and nothing a project wrote: the only
		// text the page takes unescaped.
		CSS: template.CSS(pageCSS),
		JS:  template.JS(pageJS),
	})
	if err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

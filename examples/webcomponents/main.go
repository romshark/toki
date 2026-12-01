// Command webcomponents serves a page whose web components, written in TypeScript,
// localize their texts with Toki in the language that the server picks for the page.
package main

import (
	_ "embed"
	"flag"
	"html/template"
	"log"
	"net/http"

	_ "tokiexample/webcomponents/tokibundle" // Registers the catalogs.

	"github.com/romshark/toki"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

//go:embed index.html
var indexHTML string

var index = template.Must(template.New("index").Parse(indexHTML))

// language is a locale that the page links to.
type link struct {
	Tag, Name string
	Current   bool
}

func main() {
	addr := flag.String("addr", "localhost:8080", "address to listen on")
	flag.Parse()

	// npm run build compiles the web components into web/dist.
	http.Handle("GET /dist/", http.StripPrefix("/dist/",
		http.FileServer(http.Dir("web/dist"))))
	http.HandleFunc("GET /{$}", serveIndex)

	log.Printf("listening on http://%s", *addr)
	log.Fatal(http.ListenAndServe(*addr, nil))
}

// serveIndex writes the page in the language of the query parameter lang,
// or in the one that the browser prefers.
func serveIndex(w http.ResponseWriter, r *http.Request) {
	tags, _, _ := language.ParseAcceptLanguage(r.Header.Get("Accept-Language"))
	if t, err := language.Parse(r.URL.Query().Get("lang")); err == nil {
		tags = append([]language.Tag{t}, tags...)
	}
	tr, _ := toki.Match(tags...)

	var links []link
	for l := range toki.Locales() {
		links = append(links, link{
			Tag:     l.String(),
			Name:    display.Self.Name(l),
			Current: l == tr.Locale(),
		})
	}
	err := index.Execute(w, map[string]any{
		"Lang":  tr.Locale().String(),
		"Links": links,
		// The title of the page, which shows web components written in TypeScript.
		"Title": tr.String("Toki web components"),
		// The label of the links that switch the language of the page.
		"Language": tr.String("Language"),
		// Introduces the page. The placeholder is the name of its language,
		// as Deutsch.
		"Intro": tr.String("The server wrote this page in {text}, and the web "+
			"components below write their texts in the same language.",
			display.Self.Name(tr.Locale())),
	})
	if err != nil {
		log.Print(err)
	}
}

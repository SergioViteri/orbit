package pages_test

import (
	"net/url"
	"strings"
	"testing"
)

// Zacatrus patch (sistemas/orbit-parches in the Orquestador's repo): FTS5 bm25 normalizes by the length of the
// whole row, so a long body buried a page whose title is the query. Pages whose title has every word come first.
func TestZacaSearchPutsPagesWhoseTitleHasEveryWordFirstEvenWithALongBody(t *testing.T) {
	run(t, func(t *testing.T, f *fixture) {
		long := paragraph(strings.Repeat("relleno ", 15_000) + "fin")
		book := f.owner.must(201, "POST", f.base, `{"title":"Libro de soporte"}`)
		f.owner.must(200, "PATCH", f.page(book), `{"expected_version":0,"content":`+long+`}`)
		plan := f.owner.must(201, "POST", f.base, `{"title":"Plan de Soporte IA"}`)
		f.owner.must(200, "PATCH", f.page(plan), `{"expected_version":0,"content":`+long+`}`)
		short := map[any]bool{}
		for i := 0; i < 10; i++ {
			page := f.owner.must(201, "POST", f.base, `{"title":"Nota `+strings.Repeat("x", i+1)+`"}`)
			f.owner.must(200, "PATCH", f.page(page), `{"expected_version":0,"content":`+
				paragraph("plan de libro de soporte, soporte y más soporte. fin")+`}`)
			short[page["id"]] = true
		}
		search := func(query string) []object {
			return items(f.member.must(200, "GET", f.base+"/search?q="+url.QueryEscape(query), ""))
		}
		if result := search("Libro de soporte"); len(result) != 11 || result[0]["id"] != book["id"] {
			t.Fatalf("Libro de soporte: %v", ids(result))
		}
		if result := search("plan soporte"); len(result) != 11 || result[0]["id"] != plan["id"] {
			t.Fatalf("plan soporte: %v", ids(result))
		}
		// With a word missing from every title, BM25 alone decides: the short pages go first.
		if result := search("soporte fin"); len(result) != 12 || !short[result[0]["id"]] {
			t.Fatalf("soporte fin: %v", ids(result))
		}
	})
}

package safego

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Fichiers et dossiers où une instruction go reste permise.
var bareGoAllowed = []string{
	"internal/safego/",                    // le lanceur lui-même
	"internal/diagnostics/diagnostics.go", // dépendance de safego : boucle protégée locale
	"cmd/analytics_bench/",                // outil de mesure, hors API
}

// TestNoBareGoStatement échoue si une goroutine est lancée sans safego : une
// panique y arrêterait toute l'API (docs/robustesse-alertes.md).
func TestNoBareGoStatement(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var found []string

	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if name := d.Name(); name == "testdata" || strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			for _, allowed := range bareGoAllowed {
				if strings.HasPrefix(rel, allowed) {
					return nil
				}
			}
			file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(n ast.Node) bool {
				if stmt, ok := n.(*ast.GoStmt); ok {
					found = append(found, rel+":"+strconv.Itoa(fset.Position(stmt.Pos()).Line))
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	for _, site := range found {
		t.Errorf("%s : goroutine lancée sans protection, utiliser safego.Go (docs/robustesse-alertes.md)", site)
	}
}

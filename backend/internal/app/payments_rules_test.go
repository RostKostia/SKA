package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestOnlyConfirmedFlowsRecordPayments reads the source and proves there is no way to mark an
// invoice Paid, or record money as received, except the three confirmed flows (see payments.go):
// one function inserts payments, only the flows call it, and nothing issues SQL that sets an
// invoice to paid or calls the issuer-only setAsPaid endpoints.
func TestOnlyConfirmedFlowsRecordPayments(t *testing.T) {
	fset := token.NewFileSet()
	inserters := map[string]bool{}
	callers := map[string]map[string]bool{}
	watched := map[string]bool{"recordPayment": true, "settleOneBank": true, "acceptDeclaration": true, "applyJiniusPaid": true, "payOut": true}
	var forbidden []string

	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.BasicLit:
					if x.Kind != token.STRING {
						return true
					}
					s := strings.ToLower(x.Value)
					if strings.Contains(s, "insert into payments") {
						inserters[fn.Name.Name] = true
					}
					if strings.Contains(s, "update invoices") && strings.Contains(s, "'paid'") {
						forbidden = append(forbidden, fn.Name.Name+": SQL that sets an invoice to paid")
					}
					if strings.Contains(s, "setaspaid") {
						forbidden = append(forbidden, fn.Name.Name+": the issuer-only setAsPaid endpoint")
					}
				case *ast.CallExpr:
					var name string
					switch f := x.Fun.(type) {
					case *ast.Ident:
						name = f.Name
					case *ast.SelectorExpr:
						name = f.Sel.Name
					}
					if watched[name] {
						if callers[name] == nil {
							callers[name] = map[string]bool{}
						}
						callers[name][fn.Name.Name] = true
					}
				}
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	names := func(m map[string]bool) string {
		var out []string
		for k := range m {
			out = append(out, k)
		}
		sort.Strings(out)
		return strings.Join(out, ",")
	}
	if got := names(inserters); got != "recordPayment" {
		t.Errorf("payments are inserted by %q, want only recordPayment", got)
	}
	for callee, want := range map[string]string{
		"recordPayment":     "acceptDeclaration,applyJiniusPaid,payOut,settleOneBank",
		"payOut":            "PayBill",                                // we paid a supplier: the bank debit or the Jinius reference is the evidence
		"settleOneBank":     "completeOneBank,mockCollect,skipOneDay", // mockCollect: TEMPORARY, KERDOS_MOCK_PAYMENTS
		"acceptDeclaration": "DecidePaymentDeclaration",
		"applyJiniusPaid":   "SyncJiniusInvoices,importOne", // both only when Jinius itself reports the payment
	} {
		if got := names(callers[callee]); got != want {
			t.Errorf("%s is called by %q, want %q", callee, got, want)
		}
	}
	for _, f := range forbidden {
		t.Errorf("forbidden: %s", f)
	}

	// The web app must not reach the issuer-only endpoints either.
	_ = filepath.WalkDir("../../../web", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == ".next") {
			return filepath.SkipDir
		}
		if d.IsDir() || !(strings.HasSuffix(path, ".ts") || strings.HasSuffix(path, ".tsx")) {
			return nil
		}
		if b, err := os.ReadFile(path); err == nil && strings.Contains(strings.ToLower(string(b)), "setaspaid") {
			t.Errorf("%s mentions setAsPaid", path)
		}
		return nil
	})
}

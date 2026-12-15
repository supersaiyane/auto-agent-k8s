package kube

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// mutatingVerbs are client-go methods that change cluster state.
var mutatingVerbs = map[string]bool{
	"Create": true, "Update": true, "UpdateStatus": true, "UpdateScale": true,
	"Patch": true, "Apply": true, "ApplyStatus": true, "ApplyScale": true,
	"Delete": true, "DeleteCollection": true, "Evict": true, "EvictV1": true, "EvictV1beta1": true,
}

// groupVersion matches typed client accessors such as CoreV1 or AutoscalingV2beta2.
var groupVersion = regexp.MustCompile(`^[A-Z][A-Za-z]*V[0-9]+((alpha|beta)[0-9]+)?$`)

// gateEntryPoints are the functions whose closure arguments may mutate.
var gateEntryPoints = map[string]bool{"applyMutation": true, "tryFixAction": true, "writeAgentSetting": true}

// agentSettingNames are the only constants writeAgentSetting may be called
// with (ADR-002, ADR-003, ADR-004): a write to any other object is remediation and
// must go through applyMutation.
var agentSettingNames = map[string]bool{"ScopeConfigMap": true, "ApprovalsConfigMap": true, "budgetConfigMap": true}

// namesAgentSetting reports whether a writeAgentSetting call names one of
// the agent's own ConfigMaps by its constant.
func namesAgentSetting(call *ast.CallExpr) bool {
	if len(call.Args) == 0 {
		return false
	}
	switch a := call.Args[0].(type) {
	case *ast.Ident:
		return agentSettingNames[a.Name]
	case *ast.SelectorExpr:
		return agentSettingNames[a.Sel.Name]
	}
	return false
}

// isClientMutation reports whether call is <...>.XxxV1().<Resource>(...).<Verb>(...).
func isClientMutation(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || !mutatingVerbs[sel.Sel.Name] {
		return false
	}
	// A SelfSubjectAccessReview is a question to the API server ("may I?"),
	// not a change: nothing is stored. The terminal's `auth can-i` uses it.
	if inner, ok := sel.X.(*ast.CallExpr); ok {
		if s, ok := inner.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == "SelfSubjectAccessReviews" {
			return false
		}
	}
	for x := sel.X; ; {
		c, ok := x.(*ast.CallExpr)
		if !ok {
			return false
		}
		s, ok := c.Fun.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		if groupVersion.MatchString(s.Sel.Name) {
			return true
		}
		x = s.X
	}
}

// insideGate reports whether the innermost enclosing function literal on
// stack is handed to the gate, either as an argument to a gate entry point
// or as the Apply field of a mutation literal.
func insideGate(stack []ast.Node) bool {
	for i := len(stack) - 1; i > 0; i-- {
		if _, ok := stack[i].(*ast.FuncLit); !ok {
			continue
		}
		switch parent := stack[i-1].(type) {
		case *ast.CallExpr:
			if id, ok := parent.Fun.(*ast.Ident); ok && gateEntryPoints[id.Name] {
				return id.Name != "writeAgentSetting" || namesAgentSetting(parent)
			}
			if isRetryOnConflict(parent) {
				continue // a retry closure inside the gate is still inside the gate
			}
		case *ast.KeyValueExpr:
			if id, ok := parent.Key.(*ast.Ident); ok && id.Name == "Apply" {
				return true
			}
		}
		return false
	}
	return false
}

func isRetryOnConflict(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "RetryOnConflict"
}

// insideRetry reports whether a RetryOnConflict closure encloses the call.
func insideRetry(stack []ast.Node) bool {
	for i := len(stack) - 1; i > 0; i-- {
		if _, ok := stack[i].(*ast.FuncLit); !ok {
			continue
		}
		if call, ok := stack[i-1].(*ast.CallExpr); ok && isRetryOnConflict(call) {
			return true
		}
	}
	return false
}

// TestMutationsOnlyThroughGate enforces architectural constraint 1 in
// CLAUDE.md: no code outside the gate may call a mutating client method.
// It derives the call sites from the source, so a new one cannot escape it.
func TestMutationsOnlyThroughGate(t *testing.T) {
	fset := token.NewFileSet()
	found := 0
	for _, root := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			var stack []ast.Node
			ast.Inspect(f, func(n ast.Node) bool {
				if n == nil {
					stack = stack[:len(stack)-1]
					return true
				}
				stack = append(stack, n)
				// ISS-064: a client kept in a variable hides its calls from
				// this guard and from the RBAC scan, so it is not allowed.
				for _, rhs := range assignedValues(n) {
					if storesTypedClient(rhs) {
						t.Errorf("%s: typed client stored in a variable; call it in one chain so the guard can see it",
							fset.Position(rhs.Pos()))
					}
				}
				if call, ok := n.(*ast.CallExpr); ok && isClientMutation(call) {
					found++
					if !insideGate(stack) {
						t.Errorf("%s: mutating client call outside the gate; wrap it in applyMutation or tryFixAction",
							fset.Position(call.Pos()))
					}
					// Constraint 6: a full-object Update must re-read and retry on conflict.
					if name := call.Fun.(*ast.SelectorExpr).Sel.Name; strings.HasPrefix(name, "Update") && !insideRetry(stack) {
						t.Errorf("%s: %s outside retry.RetryOnConflict; use Patch or retry", fset.Position(call.Pos()), name)
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", root, err)
		}
	}
	// A guard that matched nothing would pass forever.
	if found == 0 {
		t.Fatal("found no mutating client calls at all; the matcher is broken")
	}
	t.Logf("checked %d mutating client call sites", found)
}

// assignedValues returns the right-hand sides of an assignment or var spec.
func assignedValues(n ast.Node) []ast.Expr {
	switch v := n.(type) {
	case *ast.AssignStmt:
		return v.Rhs
	case *ast.ValueSpec:
		return v.Values
	}
	return nil
}

// storesTypedClient reports whether e evaluates to a group client
// (x.CoreV1()) or a resource client (x.CoreV1().Pods(ns)) rather than the
// result of a call on one.
func storesTypedClient(e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	if groupVersion.MatchString(sel.Sel.Name) {
		return true
	}
	inner, ok := sel.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	isel, ok := inner.Fun.(*ast.SelectorExpr)
	return ok && groupVersion.MatchString(isel.Sel.Name)
}

// isClientCall reports whether call is any typed client call, read or write.
func isClientCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	for x := sel.X; ; {
		c, ok := x.(*ast.CallExpr)
		if !ok {
			return false
		}
		s, ok := c.Fun.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		if groupVersion.MatchString(s.Sel.Name) {
			return true
		}
		x = s.X
	}
}

func usesIdent(n ast.Node, name string) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == name {
			found = true
		}
		return !found
	})
	return found
}

// TestAPIErrorsAreNotSwallowed: after a client call, an `if err != nil`
// block must use err (count it with countAPIError, log it, or return it).
// A bare continue or return hides a forbidden error, which is how RBAC
// drift went unnoticed (ISS-009, ISS-014).
func TestAPIErrorsAreNotSwallowed(t *testing.T) {
	fset := token.NewFileSet()
	checked := 0
	for _, root := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(f, func(n ast.Node) bool {
				block, ok := n.(*ast.BlockStmt)
				if !ok {
					return true
				}
				for k := 0; k < len(block.List); k++ {
					assign, ok := block.List[k].(*ast.AssignStmt)
					if !ok || len(assign.Rhs) != 1 {
						continue
					}
					call, ok := assign.Rhs[0].(*ast.CallExpr)
					if !ok || !isClientCall(call) {
						continue
					}
					// `x, _ := client.List(...)` drops the error outright (ISS-014).
					if last, ok := assign.Lhs[len(assign.Lhs)-1].(*ast.Ident); ok && last.Name == "_" {
						checked++
						t.Errorf("%s: client call error assigned to _; handle it or count it",
							fset.Position(assign.Pos()))
						continue
					}
					if k+1 >= len(block.List) {
						continue
					}
					ifs, ok := block.List[k+1].(*ast.IfStmt)
					if !ok || ifs.Init != nil {
						continue
					}
					cond, ok := ifs.Cond.(*ast.BinaryExpr)
					if !ok || cond.Op != token.NEQ || !usesIdent(cond.X, "err") {
						continue
					}
					checked++
					if !usesIdent(ifs.Body, "err") {
						t.Errorf("%s: client call error dropped; use countAPIError(err, ...) or return it",
							fset.Position(ifs.Pos()))
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", root, err)
		}
	}
	if checked == 0 {
		t.Fatal("matched no client error checks; the matcher is broken")
	}
	t.Logf("checked %d client error checks", checked)
}

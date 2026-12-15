// Command api_coverage reports REST method/path operations that lack a
// matching statically discoverable request in the rest or oauth2 packages.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const defaultSpecURL = "https://raw.githubusercontent.com/discord/discord-api-spec/main/specs/openapi.json"

type operation struct {
	method string
	path   string
}

func (o operation) String() string { return o.method + " " + o.path }

func normalizePath(path string) string {
	if query := strings.IndexByte(path, '?'); query >= 0 {
		path = path[:query]
	}
	path = strings.TrimRight(path, "/")
	if path == "" {
		path = "/"
	}
	for offset := 0; offset < len(path); {
		relativeStart := strings.IndexByte(path[offset:], '{')
		if relativeStart < 0 {
			break
		}
		start := offset + relativeStart
		relativeEnd := strings.IndexByte(path[start:], '}')
		if relativeEnd < 0 {
			break
		}
		end := start + relativeEnd
		if end == start+1 { // already normalized placeholder
			offset = end + 1
			continue
		}
		path = path[:start] + "{}" + path[end+1:]
		offset = start + 2
	}
	return path
}

func staticString(expr ast.Expr, variables map[string]string) (string, bool) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		value, err := strconv.Unquote(e.Value)
		return value, err == nil
	case *ast.Ident:
		value, ok := variables[e.Name]
		return value, ok
	case *ast.ParenExpr:
		return staticString(e.X, variables)
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		left, okLeft := staticString(e.X, variables)
		right, okRight := staticString(e.Y, variables)
		return left + right, okLeft && okRight
	case *ast.CallExpr:
		if selector, ok := e.Fun.(*ast.SelectorExpr); ok {
			if pkg, ok := selector.X.(*ast.Ident); ok &&
				((pkg.Name == "url" && selector.Sel.Name == "PathEscape") ||
					(pkg.Name == "strconv" && selector.Sel.Name == "Itoa")) {
				return "{}", true
			}
			switch selector.Sel.Name {
			case "String":
				return "{}", true
			case "QueryString", "query":
				return "", true
			}
		}
		// Local integer-to-string helpers such as rest.itoa are route
		// placeholders too. Keep this list narrow so unrelated local calls do
		// not silently turn into path segments.
		if ident, ok := e.Fun.(*ast.Ident); ok {
			switch ident.Name {
			case "itoa", "Itoa", "formatID", "formatInt":
				return "{}", true
			}
		}
		if ident, ok := e.Fun.(*ast.SelectorExpr); ok && ident.Sel.Name == "Sprintf" && len(e.Args) > 0 {
			format, ok := staticString(e.Args[0], variables)
			if !ok {
				return "", false
			}
			return strings.ReplaceAll(format, "%s", "{}"), true
		}
	}
	return "", false
}

func staticMethod(expr ast.Expr) string {
	if literal, ok := expr.(*ast.BasicLit); ok && literal.Kind == token.STRING {
		method, err := strconv.Unquote(literal.Value)
		if err == nil {
			return strings.ToUpper(method)
		}
	}
	if selector, ok := expr.(*ast.SelectorExpr); ok && strings.HasPrefix(selector.Sel.Name, "Method") {
		return strings.ToUpper(strings.TrimPrefix(selector.Sel.Name, "Method"))
	}
	return ""
}

// requestCall describes a function or method that issues an HTTP request.
// methodArg and pathArg are zero-based indexes into its argument list.
type requestCall struct {
	name             string
	methodArg        int
	pathArg          int
	allowAbsoluteURL bool
}

var restRequestCalls = []requestCall{
	{name: "Request", methodArg: 1, pathArg: 2},
	{name: "RequestNoAuth", methodArg: 1, pathArg: 2},
	{name: "RequestMultipart", methodArg: 1, pathArg: 2},
	{name: "RequestMultipartNoAuth", methodArg: 1, pathArg: 2},
	{name: "RequestMultipartFormNamedFile", methodArg: 1, pathArg: 2},
	{name: "request", methodArg: 1, pathArg: 2},
	{name: "requestMultipart", methodArg: 1, pathArg: 2},
	{name: "requestMultipartForm", methodArg: 1, pathArg: 2},
	{name: "requestRaw", methodArg: 1, pathArg: 2},
	{name: "requestWithDecoder", methodArg: 1, pathArg: 2},
}

// oauth2 routes are constructed as full Discord API URLs, sometimes through
// package-level URL constants, and bearerRequest takes the method and endpoint
// at different argument positions than the rest helpers.
var oauth2RequestCalls = []requestCall{
	{name: "bearerRequest", methodArg: 2, pathArg: 3, allowAbsoluteURL: true},
	{name: "NewRequestWithContext", methodArg: 1, pathArg: 2, allowAbsoluteURL: true},
	{name: "NewRequest", methodArg: 1, pathArg: 2, allowAbsoluteURL: true},
}

// apiURLPath converts a full Discord API URL into the API-relative path used
// by the OpenAPI specification. Non-API URLs, such as the OAuth2 authorization
// page, are not REST operations.
func apiURLPath(raw string) (string, bool) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", false
	}
	path := parsed.Path
	switch {
	case path == "/api" || path == "/api/" || path == "/api/v10" || path == "/api/v10/":
		return "/", true
	case strings.HasPrefix(path, "/api/v10/"):
		return strings.TrimPrefix(path, "/api/v10"), true
	case strings.HasPrefix(path, "/api/"):
		return strings.TrimPrefix(path, "/api"), true
	default:
		return "", false
	}
}

func scanOperations(dir string, calls []requestCall) (map[operation]struct{}, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	parsed := make([]*ast.File, 0, len(files))
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			return nil, err
		}
		parsed = append(parsed, file)
	}

	// Package-level string constants hold API base URLs in the oauth2 package.
	constants := make(map[string]string)
	for _, file := range parsed {
		for _, declaration := range file.Decls {
			general, ok := declaration.(*ast.GenDecl)
			if !ok || general.Tok != token.CONST {
				continue
			}
			for _, spec := range general.Specs {
				valueSpec, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, name := range valueSpec.Names {
					if i < len(valueSpec.Values) {
						if value, ok := staticString(valueSpec.Values[i], constants); ok {
							constants[name.Name] = value
						}
					}
				}
			}
		}
	}

	operations := make(map[operation]struct{})
	for _, file := range parsed {
		for _, declaration := range file.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || function.Body == nil {
				continue
			}
			variables := make(map[string]string, len(constants))
			for name, value := range constants {
				variables[name] = value
			}
			// Function parameters are route placeholders. Without this, a
			// helper such as DeleteInvite(code string) is reported as missing
			// even though it builds "/invites/" + code.
			if function.Type.Params != nil {
				for _, field := range function.Type.Params.List {
					for _, name := range field.Names {
						variables[name.Name] = "{}"
					}
				}
			}
			ast.Inspect(function.Body, func(node ast.Node) bool {
				switch statement := node.(type) {
				case *ast.AssignStmt:
					for i, lhs := range statement.Lhs {
						ident, ok := lhs.(*ast.Ident)
						if !ok || i >= len(statement.Rhs) {
							continue
						}
						rhs := statement.Rhs[i]
						if statement.Tok == token.ADD_ASSIGN {
							rhs = &ast.BinaryExpr{X: ident, Op: token.ADD, Y: rhs}
						}
						if value, ok := staticString(rhs, variables); ok {
							variables[ident.Name] = value
						}
					}
				case *ast.ValueSpec:
					for i, name := range statement.Names {
						if i < len(statement.Values) {
							if value, ok := staticString(statement.Values[i], variables); ok {
								variables[name.Name] = value
							}
						}
					}
				case *ast.CallExpr:
					selector, ok := statement.Fun.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					for _, call := range calls {
						if selector.Sel.Name != call.name {
							continue
						}
						if call.methodArg >= len(statement.Args) || call.pathArg >= len(statement.Args) {
							continue
						}
						method := staticMethod(statement.Args[call.methodArg])
						path, ok := staticString(statement.Args[call.pathArg], variables)
						if method == "" || !ok {
							continue
						}
						if !strings.HasPrefix(path, "/") {
							if !call.allowAbsoluteURL {
								continue
							}
							path, ok = apiURLPath(path)
							if !ok {
								continue
							}
						}
						operations[operation{method: method, path: normalizePath(path)}] = struct{}{}
					}
				}
				return true
			})
		}
	}
	return operations, nil
}

func restOperations(restDir string) (map[operation]struct{}, error) {
	return scanOperations(restDir, restRequestCalls)
}

func oauth2Operations(oauth2Dir string) (map[operation]struct{}, error) {
	return scanOperations(oauth2Dir, oauth2RequestCalls)
}

func exportedStructs(root string) (map[string]struct{}, error) {
	result := make(map[string]struct{})
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && path != root {
			name := entry.Name()
			if name == "dave-go" || name == "docs" || name == "node_modules" || name == "scripts" || strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		for _, declaration := range file.Decls {
			general, ok := declaration.(*ast.GenDecl)
			if !ok || general.Tok != token.TYPE {
				continue
			}
			for _, spec := range general.Specs {
				typeSpec, ok := spec.(*ast.TypeSpec)
				if !ok || !typeSpec.Name.IsExported() {
					continue
				}
				if _, ok := typeSpec.Type.(*ast.StructType); ok {
					result[typeSpec.Name.Name] = struct{}{}
				}
			}
		}
		return nil
	})
	return result, err
}

func specOperations(data []byte) (map[operation]struct{}, error) {
	var document struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(data, &document); err != nil {
		return nil, err
	}
	operations := make(map[operation]struct{})
	for path, methods := range document.Paths {
		for method := range methods {
			upper := strings.ToUpper(method)
			if upper == "GET" || upper == "POST" || upper == "PUT" || upper == "PATCH" || upper == "DELETE" || upper == "HEAD" || upper == "OPTIONS" {
				operations[operation{method: upper, path: normalizePath(path)}] = struct{}{}
			}
		}
	}
	return operations, nil
}

func loadSpec(specPath, specURL string) ([]byte, error) {
	var data []byte
	if specPath != "" {
		var err error
		data, err = os.ReadFile(specPath)
		if err != nil {
			return nil, err
		}
	} else {
		parsed, err := url.Parse(specURL)
		if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") {
			return nil, fmt.Errorf("invalid spec URL %q", specURL)
		}
		client := &http.Client{Timeout: 30 * time.Second}
		request, err := http.NewRequest(http.MethodGet, specURL, nil)
		if err != nil {
			return nil, err
		}
		request.Header.Set("User-Agent", "discord.go-api-coverage/1")
		response, err := client.Do(request)
		if err != nil {
			return nil, err
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("spec download returned HTTP %d", response.StatusCode)
		}
		data, err = io.ReadAll(response.Body)
		if err != nil {
			return nil, err
		}
	}
	var spec struct {
		Paths json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(data, &spec); err != nil {
		return nil, err
	}
	if len(spec.Paths) == 0 {
		return nil, fmt.Errorf("spec has no paths object")
	}
	return data, nil
}

func run() error {
	specPath := flag.String("spec", "", "read an OpenAPI JSON file instead of downloading it")
	specURL := flag.String("spec-url", defaultSpecURL, "OpenAPI JSON URL")
	root := flag.String("root", ".", "repository root")
	fail := flag.Bool("fail-on-untracked", false, "exit non-zero when spec operations lack matching REST calls")
	flag.Parse()

	spec, err := loadSpec(*specPath, *specURL)
	if err != nil {
		return err
	}
	all, err := specOperations(spec)
	if err != nil {
		return err
	}
	implemented, err := restOperations(filepath.Join(*root, "rest"))
	if err != nil {
		return err
	}
	oauth2Implemented, err := oauth2Operations(filepath.Join(*root, "oauth2"))
	if err != nil {
		return err
	}
	for operation := range oauth2Implemented {
		implemented[operation] = struct{}{}
	}
	missing := make([]operation, 0)
	for operation := range all {
		if _, ok := implemented[operation]; !ok {
			missing = append(missing, operation)
		}
	}
	// Preserve stable summary ordering in CI logs.
	for i := 0; i < len(missing); i++ {
		for j := i + 1; j < len(missing); j++ {
			if missing[j].String() < missing[i].String() {
				missing[i], missing[j] = missing[j], missing[i]
			}
		}
	}
	covered := len(all) - len(missing)
	percent := 100.0
	if len(all) > 0 {
		percent = 100 * float64(covered) / float64(len(all))
	}
	var schemaDocument struct {
		Components struct {
			Schemas map[string]json.RawMessage `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(spec, &schemaDocument); err != nil {
		return err
	}
	structNames, err := exportedStructs(*root)
	if err != nil {
		return err
	}
	matchedSchemas := 0
	var unmatchedSchemas []string
	for name := range schemaDocument.Components.Schemas {
		if _, ok := structNames[name]; ok {
			matchedSchemas++
		} else {
			unmatchedSchemas = append(unmatchedSchemas, name)
		}
	}
	for i := 0; i < len(unmatchedSchemas); i++ {
		for j := i + 1; j < len(unmatchedSchemas); j++ {
			if unmatchedSchemas[j] < unmatchedSchemas[i] {
				unmatchedSchemas[i], unmatchedSchemas[j] = unmatchedSchemas[j], unmatchedSchemas[i]
			}
		}
	}
	fmt.Println("# Discord REST operation inventory")
	fmt.Println()
	fmt.Printf("Spec operations: **%d**\n", len(all))
	fmt.Printf("Statically detected REST operations: **%d**\n", len(implemented))
	fmt.Printf("Exact method/path matches: **%d/%d (%.1f%%)**\n", covered, len(all), percent)
	fmt.Println()
	fmt.Printf("OpenAPI schemas: **%d**\n", len(schemaDocument.Components.Schemas))
	fmt.Printf("Exported Go structs: **%d**\n", len(structNames))
	fmt.Printf("Exact-name Go struct matches: **%d**\n", matchedSchemas)
	fmt.Println()
	fmt.Println("> Static inventory only. Exact-name model matching is a heuristic; it does not verify field parity, Gateway events, or semantic behavior. Unresolved dynamic routes may be reported as missing.")
	fmt.Println()
	fmt.Println("## Spec operations without a detected REST call")
	fmt.Println()
	for _, missingOperation := range missing {
		fmt.Printf("- `%s`\n", missingOperation.String())
	}
	if len(missing) == 0 {
		fmt.Println("- None")
	}
	fmt.Println()
	fmt.Println("## OpenAPI schemas without an exact-name exported Go struct")
	fmt.Println()
	for _, name := range unmatchedSchemas {
		fmt.Printf("- `%s`\n", name)
	}
	if len(unmatchedSchemas) == 0 {
		fmt.Println("- None")
	}
	if *fail && len(missing) > 0 {
		return fmt.Errorf("%d OpenAPI operations are not matched", len(missing))
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

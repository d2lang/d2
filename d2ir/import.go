package d2ir

import (
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2parser"
)

// ErrImportsDisabled is returned when D2 source requests an import but the
// caller did not provide CompileOptions.FS.
var ErrImportsDisabled = errors.New("d2ir: imports are disabled; provide CompileOptions.FS to enable them")

// MaxImportDepth is the maximum number of imported files permitted in one
// active import chain. The root source file is not counted.
const MaxImportDepth = 128

func (c *compiler) pushImportStack(imp *d2ast.Import) (string, bool) {
	impPath := imp.PathWithPre()
	if impPath == "" && imp.Range != (d2ast.Range{}) {
		c.errorf(imp, "imports must specify a path to import")
		return "", false
	}
	impPath = c.resolveImportPath(impPath)

	if len(c.importStack) > 0 && len(c.importStack)-1 >= MaxImportDepth {
		c.errorf(imp, "maximum import depth of %d exceeded", MaxImportDepth)
		return "", false
	}

	for i, p := range c.importStack {
		if impPath == p {
			c.errorf(imp, "detected cyclic import chain: %s", formatCyclicChain(c.importStack[i:]))
			return "", false
		}
	}

	c.importStack = append(c.importStack, impPath)
	return impPath, true
}

func (c *compiler) resolveImportPath(name string) string {
	if len(c.importStack) == 0 {
		return name
	}
	if path.Ext(name) != ".d2" {
		name += ".d2"
	}
	parent := c.importStack[len(c.importStack)-1]
	if resolver, ok := c.fs.(interface {
		ResolveImportPath(parent, name string) string
	}); ok {
		return resolver.ResolveImportPath(parent, name)
	}
	// fs.FS names are slash-separated on every platform. A backslash can
	// be part of a virtual directory name.
	if path.IsAbs(name) {
		return name
	}
	return path.Join(path.Dir(parent), name)
}

func (c *compiler) popImportStack() {
	c.importStack = c.importStack[:len(c.importStack)-1]
}

func formatCyclicChain(cyclicChain []string) string {
	var b strings.Builder
	for _, p := range cyclicChain {
		b.WriteString(p)
		b.WriteString(" -> ")
	}
	b.WriteString(cyclicChain[0])
	return b.String()
}

// Returns either *Map or *Field.
func (c *compiler) _import(imp *d2ast.Import, importer Node) (Node, bool) {
	_, fieldImport := importer.(*Field)
	i := len(c.filterImports)
	c.filterImports = append(c.filterImports, filterImport{site: importer, source: imp})
	node, ok := c.__import(imp, importTemplateSafeAt(importer), fieldImport)
	if ok && len(c.globRefContextStack) != 0 {
		// The import supplies the value of this glob; a cached direct
		// import of the same file must keep its own provenance.
		switch src := node.(type) {
		case *Field:
			src.markImplicit(implicitGlob)
		case *Map:
			src.markImplicit(implicitGlob)
		}
	}
	if ok && NodeBoardKind(importer) != "" {
		switch src := node.(type) {
		case *Map:
			markImportedPlaybackRoot(src)
		case *Field:
			// Board selections retain their file ancestry. A detached, cached
			// data field is not a board, even if its contents resemble one.
			if src.Parent() != nil && NodeBoardKind(src) != "" {
				markImportedPlaybackRoot(RootMap(ParentMap(src)))
			}
		}
	}
	errors := c.filterImports[i].errors
	c.filterImports = c.filterImports[:i]
	if !ok || len(errors) == 0 {
		return node, ok
	}
	selected := importFilterPath(node)
	destination := importFilterPath(importer)
	reported := make(map[d2ast.Error]struct{})
	for _, e := range errors {
		// An error on a selected field or one of its ancestors/descendants
		// can affect the result. A sibling export's filters cannot.
		n := min(len(selected), len(e.path))
		if !sameFilterPath(selected[:n], e.path[:n]) {
			continue
		}
		if i > 0 {
			// Keep the candidate's path below the attachment. An importing
			// file may select a narrower export from this module in turn.
			e.path = append(slices.Clip(destination), e.path[n:]...)
			parent := &c.filterImports[i-1]
			parent.errors = append(parent.errors, e)
		} else if _, seen := reported[e.err]; !seen {
			c.err.Errors = append(c.err.Errors, e.err)
			reported[e.err] = struct{}{}
		}
	}
	return node, ok
}

type filterImportError struct {
	path []d2ast.String
	err  d2ast.Error
}

// Use the effective field names so a path survives an import overlay or copy.
// An edge belongs to its containing export, but cannot be selected by name.
func importFilterPath(n Node) (path []d2ast.String) {
	for ; n != nil; n = n.Parent() {
		switch n := n.(type) {
		case *Field:
			if !n.Root() {
				path = append(path, n.Name)
			}
		case *Edge:
			path = append(path, nil)
		}
	}
	slices.Reverse(path)
	return path
}

func sameFilterPath(a, b []d2ast.String) bool {
	return slices.EqualFunc(a, b, func(x, y d2ast.String) bool {
		return x == y || (x != nil && y != nil && makeFieldIndexKey(x) == makeFieldIndexKey(y))
	})
}

func (c *compiler) reportFilterImportError(site Node, err d2ast.Error) {
	if len(c.filterImports) == 0 {
		c.err.Errors = append(c.err.Errors, err)
		return
	}
	frame := &c.filterImports[len(c.filterImports)-1]
	frame.errors = append(frame.errors, filterImportError{importFilterPath(site), err})
}

func (c *compiler) selectImport(ir *Map, imp *d2ast.Import) (Node, bool) {
	nilScopeMap(ir)
	if ida := imp.IDA(); len(ida) > 0 {
		f := ir.getFieldIndexedMode(ida, true)
		if f == nil {
			c.errorf(imp, "import key %q doesn't exist inside import", d2format.Format(d2ast.MakeKeyPathString(ida)))
			return nil, false
		}
		return f, true
	}
	return ir, true
}

func (c *compiler) __import(imp *d2ast.Import, templateSafe, fieldImport bool) (Node, bool) {
	if c.stopped() {
		return nil, false
	}
	impPath, ok := c.pushImportStack(imp)
	if !ok {
		return nil, false
	}
	defer c.popImportStack()

	// Only get immediate imports.
	if len(c.importStack) == 2 {
		if _, ok := c.seenImports[impPath]; !ok {
			c.imports = append(c.imports, imp.PathWithPre())
		}
	}

	cacheable := templateSafe && len(c.globContexts()) == 0 && len(c.mapRefContextStack) == 0
	if cacheable {
		if template := c.importTemplates[impPath]; template != nil {
			c.seenImports[impPath] = struct{}{}
			if ida := imp.IDA(); fieldImport && !imp.Spread && len(ida) > 0 && template.canSelect() {
				selected := template.ir.getFieldIndexedMode(ida, true)
				if selected == nil {
					c.errorf(imp, "import key %q doesn't exist inside import", d2format.Format(d2ast.MakeKeyPathString(ida)))
					return nil, false
				}
				if !c.reserveImportCopy(imp, selected) {
					return nil, false
				}
				field := cloneImportField(selected)
				order := c.nextFieldOrder()
				field.nestDeclarationOrder(&order)
				nilScopeMap(field)
				return field, true
			}
			if !c.reserveImportCopy(imp, template.ir) {
				return nil, false
			}
			ir := cloneImportMap(template.ir)
			order := c.nextFieldOrder()
			ir.nestDeclarationOrder(&order)
			return c.selectImport(ir, imp)
		}
	}

	errCount := len(c.err.Errors)
	filterReads := c.filterReads
	ast, openErr, ok := c.loadImportAST(impPath, imp, c.err)
	if !ok {
		if openErr != nil {
			c.errorf(imp, "failed to import %q: %v", impPath, openErr)
		}
		return nil, false
	}

	ir := &Map{}
	ir.initRoot()
	ir.parent.(*Field).References[0].context.Scope = ast

	c.compileMap(ir, ast, ast)
	if c.stopped() {
		return nil, false
	}

	// Try the imported scope first. A variable may belong to the importer,
	// so discard both speculative errors and their deduplication entries.
	// Otherwise an early error can hide the final diagnostic.
	saved := c.err
	c.err = &d2parser.ParseError{Errors: slices.Clone(saved.Errors)}
	c.compileSubstitutions(ir, nil)
	c.err = saved
	if c.stopped() {
		return nil, false
	}

	c.seenImports[impPath] = struct{}{}
	// A variable-dependent filter may have read a binding supplied by the caller.
	if cacheable && len(c.err.Errors) == errCount && filterReads == c.filterReads {
		if !c.reserveImportCopy(imp, ir) {
			return nil, false
		}
		c.importTemplates[impPath] = &importTemplate{ir: cloneImportMap(ir)}
	}

	return c.selectImport(ir, imp)
}

// Imported IR templates are context independent for ordinary maps. Board
// imports are different: scenario and step inheritance is established while
// the import is attached to its destination board. Keep the parsed-AST cache
// there, but compile a fresh IR instance so board order and inheritance retain
// their source semantics.
func importTemplateSafeAt(n Node) bool {
	for n != nil {
		if kind := NodeBoardKind(n); kind != "" {
			root := false
			switch n := n.(type) {
			case *Field:
				root = n.Root()
			case *Map:
				root = n.Root()
			}
			if !root {
				return false
			}
		}
		n = n.Parent()
	}
	return true
}

func (c *compiler) peekImport(imp *d2ast.Import) (*Map, bool) {
	impPath := imp.PathWithPre()
	if impPath == "" && imp.Range != (d2ast.Range{}) {
		return nil, false
	}

	impPath = c.resolveImportPath(impPath)

	// Use a separate parse error to avoid polluting the main one
	localErr := &d2parser.ParseError{}
	ast, _, ok := c.loadImportAST(impPath, imp, localErr)
	if !ok {
		return nil, false
	}

	ir := &Map{}
	ir.initRoot()
	ir.parent.(*Field).References[0].context.Scope = ast

	c.compileMap(ir, ast, ast)
	if c.stopped() {
		return nil, false
	}

	return ir, true
}

func (c *compiler) loadImportAST(impPath string, source d2ast.Node, parseErr *d2parser.ParseError) (*d2ast.Map, error, bool) {
	if ast := c.parsedImports[impPath]; ast != nil {
		if !c.reserveASTCopy(source, ast, c.variableExpansion.reserveImportAndClass) {
			return nil, nil, false
		}
		cloned, err := cloneASTMapContext(c.ctx, ast)
		if err != nil {
			c.handleVariableExpansionWalkError(err)
			return nil, nil, false
		}
		return cloned, nil, true
	}

	if c.fs == nil {
		return nil, ErrImportsDisabled, false
	}
	f, err := c.fs.Open(impPath)
	if err != nil {
		return nil, err, false
	}
	defer f.Close()

	ast, err := d2parser.ParseContext(c.ctx, impPath, f, &d2parser.ParseOptions{
		UTF16Pos:              c.utf16Pos,
		FixedPositionEncoding: c.fixedPositionEncoding,
		ParseError:            parseErr,
	})
	if err != nil {
		return nil, nil, false
	}
	c.parsedImports[impPath] = ast
	if !c.reserveASTCopy(source, ast, c.variableExpansion.reserveImportAndClass) {
		return nil, nil, false
	}
	cloned, err := cloneASTMapContext(c.ctx, ast)
	if err != nil {
		c.handleVariableExpansionWalkError(err)
		return nil, nil, false
	}
	return cloned, nil, true
}

func (ctx *RefContext) clearImportScope() {
	if ctx.ScopeMap != nil {
		ctx.importedVarsEscape = ctx.escapesVariables()
		ctx.ScopeMap = nil
	}
}

func nilScopeMap(n Node) {
	keepGlobScopes(n.Map())
	clearScopeMaps(n)
}

// keepGlobScopes gives every glob its own context. What a glob created shares it
// and is about to lose its scope, but the glob can still be applied.
func keepGlobScopes(m *Map) {
	if m == nil {
		return
	}
	for _, g := range m.globs {
		g.refctx = g.refctx.Copy()
	}
	for _, f := range m.Fields {
		keepGlobScopes(f.Map())
	}
	for _, e := range m.Edges {
		keepGlobScopes(e.Map())
	}
}

func clearScopeMaps(n Node) {
	switch n := n.(type) {
	case *Map:
		for _, f := range n.Fields {
			clearScopeMaps(f)
		}
		for _, e := range n.Edges {
			clearScopeMaps(e)
		}
	case *Edge:
		for _, r := range n.References {
			r.context.clearImportScope()
		}
		if n.Map() != nil {
			clearScopeMaps(n.Map())
		}
	case *Field:
		for _, r := range n.References {
			r.context.clearImportScope()
		}
		if n.Map() != nil {
			clearScopeMaps(n.Map())
		}
	}
}

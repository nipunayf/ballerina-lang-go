// Copyright (c) 2026, WSO2 LLC. (http://www.wso2.com).
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package runner

import (
	"fmt"
	"strings"

	"github.com/ballerina-nutcracker/ballerina/bir"
	"github.com/ballerina-nutcracker/ballerina/projects"
	"github.com/ballerina-nutcracker/ballerina/st"
)

func walk(node st.Node, visit func(st.Node) error) error {
	if node == nil {
		return nil
	}
	if err := visit(node); err != nil {
		return err
	}
	if n, ok := node.(st.NonTerminalNode); ok {
		for child := range n.ChildNodes() {
			if err := walk(child, visit); err != nil {
				return err
			}
		}
	}
	return nil
}

func identifier(token st.Token) string {
	if token == nil {
		return ""
	}
	return strings.TrimPrefix(token.Text(), "'")
}

func allowedEmbedded(org, name string) bool {
	if org != "ballerina" {
		return false
	}
	switch name {
	case "io", "lang.__internal", "lang.array", "lang.boolean", "lang.decimal", "lang.error", "lang.float", "lang.int", "lang.map", "lang.object", "lang.runtime", "lang.string", "lang.value", "lang.xml":
		return true
	}
	return false
}

func checkCapabilities(pkg *projects.Package) error {
	for _, dep := range pkg.Manifest().Dependencies() {
		if !allowedEmbedded(dep.Org().Value(), dep.Name().Value()) {
			return fmt.Errorf("unsupported dependency: %s/%s", dep.Org().Value(), dep.Name().Value())
		}
	}
	local := make(map[string]bool)
	for _, m := range pkg.Modules() {
		local[m.Descriptor().Name().String()] = true
	}
	for _, m := range pkg.Modules() {
		ids := append(m.DocumentIDs(), m.TestDocumentIDs()...)
		for _, id := range ids {
			doc := m.Document(id)
			if doc == nil {
				return fmt.Errorf("missing source document")
			}
			tree := doc.SyntaxTree()
			aliases := make(map[string]bool)
			err := walk(tree.RootNode, func(n st.Node) error {
				imp, ok := n.(*st.ImportDeclarationNode)
				if !ok {
					return nil
				}
				org := ""
				if imp.OrgName() != nil {
					org = identifier(imp.OrgName().OrgName())
				}
				parts := imp.ModuleName()
				var names []string
				for part := range parts.Iterator() {
					names = append(names, identifier(part))
				}
				name := strings.Join(names, ".")
				if !(local[name] && (org == "" || org == pkg.PackageOrg().Value())) && !allowedEmbedded(org, name) {
					return fmt.Errorf("unsupported import: %s/%s", org, name)
				}
				if org == "ballerina" && name == "io" {
					alias := "io"
					if imp.Prefix() != nil {
						alias = identifier(imp.Prefix().Prefix())
					}
					aliases[alias] = true
				}
				return nil
			})
			if err != nil {
				return fmt.Errorf("%s: %w", doc.Name(), err)
			}
			err = walk(tree.RootNode, func(n st.Node) error {
				switch n.Kind() {
				case st.EXTERNAL_FUNCTION_BODY:
					return fmt.Errorf("external functions are not supported")
				case st.SERVICE_DECLARATION:
					return fmt.Errorf("services are not supported")
				case st.LISTENER_DECLARATION:
					return fmt.Errorf("listeners are not supported")
				}
				if ref, ok := n.(*st.QualifiedNameReferenceNode); ok && aliases[identifier(ref.ModulePrefix())] {
					name := identifier(ref.Identifier())
					switch name {
					case "print", "println", "fprint", "fprintln", "stdout", "stderr":
						return nil
					}
					return fmt.Errorf("unsupported io:%s reference", name)
				}
				return nil
			})
			if err != nil {
				return fmt.Errorf("%s: %w", doc.Name(), err)
			}
		}
	}
	return nil
}

func checkGraph(pkg *projects.Package) error {
	resolution := pkg.Resolution()
	if resolution == nil || resolution.DependencyGraph() == nil {
		return fmt.Errorf("no resolved dependency graph")
	}
	root := pkg.Descriptor()
	for _, dep := range resolution.DependencyGraph().ToTopologicallySortedList() {
		if dep != root && !allowedEmbedded(dep.Org().Value(), dep.Name().Value()) {
			return fmt.Errorf("unsupported resolved dependency: %s/%s", dep.Org().Value(), dep.Name().Value())
		}
	}
	return nil
}

func checkBIR(root *bir.BIRPackage, packages []*bir.BIRPackage) error {
	if root == nil || root.MainFunction == nil {
		return fmt.Errorf("a default-module main is required")
	}
	main := root.MainFunction
	if main.ArgsCount != 0 || len(main.RequiredParams) != 0 || len(main.Parameters) != 0 || main.RestParams != nil {
		return fmt.Errorf("main parameters are not supported")
	}
	for _, pkg := range packages {
		if pkg == nil {
			return fmt.Errorf("missing BIR package")
		}
		if pkg != root && pkg.MainFunction != nil {
			return fmt.Errorf("additional module main is not supported")
		}
		if pkg.StartFunction != nil || pkg.GracefulStopFunction != nil || pkg.ImmediateStopFunction != nil {
			return fmt.Errorf("listener lifecycle hooks are not supported")
		}
	}
	return nil
}

func checkMain(pkg *projects.Package) error {
	found := false
	syntaxErrors := false
	for _, m := range pkg.Modules() {
		for _, id := range m.DocumentIDs() {
			tree := m.Document(id).SyntaxTree()
			if tree.HasDiagnostics() {
				syntaxErrors = true
				continue
			}
			err := walk(tree.RootNode, func(n st.Node) error {
				fn, ok := n.(*st.FunctionDefinition)
				if !ok || fn.Kind() != st.FUNCTION_DEFINITION || identifier(fn.FunctionName()) != "main" {
					return nil
				}
				if m.Descriptor().Name().String() != pkg.PackageName().Value() {
					return fmt.Errorf("additional module main is not supported")
				}
				params := fn.FunctionSignature().Parameters()
				if params.Size() != 0 {
					return fmt.Errorf("main parameters are not supported")
				}
				found = true
				return nil
			})
			if err != nil {
				return err
			}
		}
	}
	if !found && !syntaxErrors {
		return fmt.Errorf("a default-module main is required")
	}
	return nil
}

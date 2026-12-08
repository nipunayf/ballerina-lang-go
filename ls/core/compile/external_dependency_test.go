// Copyright (c) 2026, WSO2 LLC. (http://www.wso2.com).
//
// WSO2 LLC licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS, WITHOUT
// WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied. See the
// License for the specific language governing permissions and limitations
// under the License.

package compile

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ballerina-nutcracker/ballerina/ls/core/event"
	"github.com/ballerina-nutcracker/ballerina/ls/core/workspace"
	"github.com/ballerina-nutcracker/ballerina/projects"
	"github.com/ballerina-nutcracker/ballerina/semantics"
)

const externalDependencySource = "import acme/dep;\n\npublic function main() {\n    dep:Public value = {};\n}\n"

func TestPackageDriver_UnchangedExternalDependencyCarriesForward(t *testing.T) {
	t.Parallel()
	projectService, packageOne, documentURI := openExternalDependencyFixture(t)
	generationOne := newPackageDriver(packageOne, projectService.OpenText, nil, nil)
	generationOne.advanceAll(stageTopLevelTypeResolved)
	committed := generationOne.snapshotForCommit()
	externalOne := externalSnapshots(t, packageOne, committed)

	applyOpen(t, projectService, documentURI, externalDependencySource+"\n")
	project, err := projectService.Project(documentURI)
	if err != nil || project == nil {
		t.Fatalf("Project: %v", err)
	}
	packageTwo := project.CurrentPackage()
	generationTwo := newPackageDriver(packageTwo, projectService.OpenText, &packageGenState{modules: committed}, nil)
	generationTwo.advanceAll(stageTopLevelTypeResolved)
	externalTwo := externalSnapshots(t, packageTwo, generationTwo.snapshotForCommit())

	for id, snapshotOne := range externalOne {
		snapshotTwo, ok := externalTwo[id]
		if !ok {
			t.Fatalf("external module %v missing from generation two", id)
		}
		if snapshotTwo.driver != snapshotOne.driver {
			t.Errorf("external module %v was rebuilt despite unchanged content", id)
		}
	}
	if len(generationTwo.externalProjections) == 0 {
		t.Fatal("unchanged external dependency must still supply a projection")
	}
}

func TestPackageDriver_EditedExternalDependencyRecompiles(t *testing.T) {
	t.Parallel()
	projectService, packageOne, documentURI := openExternalDependencyFixture(t)
	generationOne := newPackageDriver(packageOne, projectService.OpenText, nil, nil)
	generationOne.advanceAll(stageTopLevelTypeResolved)
	committed := generationOne.snapshotForCommit()
	externalOne := externalSnapshots(t, packageOne, committed)

	dependencyPackage := resolvedExternalDependency(t, packageOne)
	dependencyModule := dependencyPackage.ModuleByName(mustModuleName(t, dependencyPackage, "dep"))
	dependencyDocument := dependencyModule.Document(dependencyModule.DocumentIDs()[0])
	dependencyDocument.Modify().WithContent("public type Public record { string changed; };\n").Apply()
	applyOpen(t, projectService, documentURI, externalDependencySource+"\n")
	project, err := projectService.Project(documentURI)
	if err != nil || project == nil {
		t.Fatalf("Project: %v", err)
	}
	packageTwo := project.CurrentPackage()
	generationTwo := newPackageDriver(packageTwo, projectService.OpenText, &packageGenState{modules: committed}, nil)
	generationTwo.advanceAll(stageTopLevelTypeResolved)
	externalTwo := externalSnapshots(t, packageTwo, generationTwo.snapshotForCommit())

	edited := make(map[projects.ModuleID]bool)
	for _, id := range dependencyPackage.ModuleIDs() {
		edited[id] = true
	}
	compared := 0
	for id, snapshotOne := range externalOne {
		if !edited[id] {
			continue
		}
		compared++
		snapshotTwo, ok := externalTwo[id]
		if !ok {
			t.Fatalf("external module %v missing from generation two", id)
		}
		if snapshotTwo.driver == snapshotOne.driver {
			t.Errorf("external module %v was carried forward after its content changed", id)
		}
	}
	if compared == 0 {
		t.Fatal("edited dependency module was not among the external snapshots")
	}
}

func openExternalDependencyFixture(t *testing.T) (*workspace.ProjectService, *projects.Package, workspace.DocumentURI) {
	t.Helper()
	root := t.TempDir()
	writeExternalDependencyFixture(t, root)

	bus := event.New()
	t.Cleanup(bus.Close)
	repository := projects.NewFileSystemRepository(os.DirFS(filepath.Join(root, "repository")), ".")
	projectService := workspace.New(os.DirFS, bus, workspace.WithRepositories([]projects.Repository{repository}))
	documentPath := filepath.Join(root, "main.bal")
	documentURI := fileURI(t, documentPath)
	applyOpen(t, projectService, documentURI, externalDependencySource)
	project, err := projectService.Project(documentURI)
	if err != nil || project == nil {
		t.Fatalf("Project: %v", err)
	}
	packageNode := project.CurrentPackage()
	if packageNode == nil {
		t.Fatal("CurrentPackage() = nil")
	}
	return projectService, packageNode, documentURI
}

func writeExternalDependencyFixture(t *testing.T, root string) {
	t.Helper()
	files := map[string]string{
		"Ballerina.toml": "[package]\norg = \"test\"\nname = \"main\"\nversion = \"0.1.0\"\n",
		"main.bal":       externalDependencySource,
		"repository/acme/dep/0.1.0/go1.27/bala.json":             "{\"bala_version\":\"3.0.0\"}\n",
		"repository/acme/dep/0.1.0/go1.27/package.json":          "{\"organization\":\"acme\",\"name\":\"dep\",\"version\":\"0.1.0\",\"platform\":\"go1.27\",\"modules\":[]}\n",
		"repository/acme/dep/0.1.0/go1.27/dependency-graph.json": "{\"packages\":[{\"org\":\"acme\",\"name\":\"dep\",\"version\":\"0.1.0\",\"dependencies\":[],\"modules\":[]}],\"modules\":[{\"org\":\"acme\",\"package_name\":\"dep\",\"version\":\"0.1.0\",\"module_name\":\"dep\",\"dependencies\":[]}]}\n",
		"repository/acme/dep/0.1.0/go1.27/modules/dep/dep.bal":   "public type Public record {};\n",
	}
	for name, content := range files {
		fileName := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(fileName), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", filepath.Dir(fileName), err)
		}
		if err := os.WriteFile(fileName, []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", fileName, err)
		}
	}
}

func resolvedExternalDependency(t *testing.T, pkg *projects.Package) *projects.Package {
	t.Helper()
	for _, descriptor := range pkg.Resolution().ResolvedDependencies() {
		responses := pkg.Project().Environment().PackageResolver().ResolvePackages(
			context.Background(), []projects.ResolutionRequest{projects.NewResolutionRequest(*descriptor)}, pkg.Project().Environment().ResolutionOptions(),
		)
		if len(responses) == 1 && responses[0].IsResolved() && responses[0].Package() != nil {
			return responses[0].Package()
		}
	}
	t.Fatal("external dependency did not resolve")
	return nil
}

func externalSnapshots(t *testing.T, pkg *projects.Package, snapshots map[projects.ModuleID]moduleGenSnapshot) map[projects.ModuleID]moduleGenSnapshot {
	t.Helper()
	local := make(map[projects.ModuleID]bool)
	for _, id := range pkg.ModuleIDs() {
		local[id] = true
	}
	external := make(map[projects.ModuleID]moduleGenSnapshot)
	for id, snapshot := range snapshots {
		if !local[id] {
			external[id] = snapshot
		}
	}
	if len(external) == 0 {
		t.Fatal("external dependency modules were not committed")
	}
	return external
}

func TestTransitiveStandardLibraryImport(t *testing.T) {
	for _, imports := range []string{"import ballerina/http;\nimport ballerina/io;\n", "import ballerina/io;\nimport ballerina/http;\n"} {
		t.Run(imports, func(t *testing.T) {
			ps, svc := newTestServices(t)
			u := tempFileURI(t, "main.bal")
			applyOpen(t, ps, u, imports+`
http:Client cl = check new ("https://microsoftedge.github.io/Demos/json-dummy-data/64KB.json");
public function main() returns error? {
 json val = check cl->get("");
 io:println(val);
}
`)
			requireNoUnknown(t, compileMessages(t, svc, u))
			_, pkg := currentPackage(t, ps, u)
			pd := newPackageDriver(pkg, ps.OpenText, nil, nil)
			pd.advanceAll(stageTopLevelTypeResolved)
			identifier := semantics.PackageIdentifier{OrgName: "ballerina", ModuleName: "io"}
			if _, ok := pd.publicSymbols[identifier]; !ok {
				t.Error("root missing IO exports")
			}
			if _, ok := pd.externalProjections[identifier]; !ok {
				t.Error("root missing IO projection")
			}
		})
	}
}

func TestExternalImportBoundaries(t *testing.T) {
	for _, tc := range []struct{ name, source, want string }{
		{"io-only", "import ballerina/io;\npublic function main() { io:println(\"hello\"); }\n", ""},
		{"http-only", "import ballerina/http;\npublic function main() { io:println(\"x\"); }\n", "Unknown symbol: println"},
		{"missing-package", "import absent/missing;\npublic function main() {}\n", "Unknown import"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ps, svc := newTestServices(t)
			u := tempFileURI(t, "main.bal")
			applyOpen(t, ps, u, tc.source)
			messages := compileMessages(t, svc, u)
			if tc.want == "" {
				if len(messages) != 0 {
					t.Fatalf("diagnostics = %q, want none", messages)
				}
				return
			}
			for _, message := range messages {
				if strings.Contains(message, tc.want) {
					return
				}
			}
			t.Fatalf("diagnostics = %q, want %q", messages, tc.want)
		})
	}
}

func TestTransitiveLocalRepositoryImport(t *testing.T) {
	root := t.TempDir()
	const source = "import acme/alpha;\nimport acme/beta;\npublic function main() { int a = alpha:value(); int b = beta:value(); }\n"
	files := map[string]string{
		"Ballerina.toml": "[package]\norg = \"test\"\nname = \"main\"\nversion = \"0.1.0\"\n",
		"main.bal":       source,
	}
	for name, source := range map[string]string{"alpha": "import acme/beta;\npublic function value() returns int { return beta:value(); }\n", "beta": "public function value() returns int { return 42; }\n"} {
		base := "repository/acme/" + name + "/0.1.0/go1.27/"
		files[base+"bala.json"] = `{"bala_version":"3.0.0"}`
		files[base+"package.json"] = `{"organization":"acme","name":"` + name + `","version":"0.1.0","platform":"go1.27","modules":[]}`
		dependencies := "[]"
		if name == "alpha" {
			dependencies = `[{"org":"acme","name":"beta","version":"0.1.0"}]`
		}
		files[base+"dependency-graph.json"] = `{"packages":[{"org":"acme","name":"` + name + `","version":"0.1.0","dependencies":` + dependencies + `,"modules":[]}],"modules":[{"org":"acme","package_name":"` + name + `","version":"0.1.0","module_name":"` + name + `","dependencies":[]}]}`
		files[base+"modules/"+name+"/main.bal"] = source
	}
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bus := event.New()
	repository := projects.NewFileSystemRepository(os.DirFS(filepath.Join(root, "repository")), ".")
	ps := workspace.New(os.DirFS, bus, workspace.WithRepositories([]projects.Repository{repository}))
	svc := New(ps, bus, WithDebounce(0))
	t.Cleanup(func() { svc.Shutdown(); bus.Close() })
	u := fileURI(t, filepath.Join(root, "main.bal"))
	applyOpen(t, ps, u, source)
	requireNoUnknown(t, compileMessages(t, svc, u))
}

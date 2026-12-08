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
	"sync"

	_ "github.com/ballerina-nutcracker/ballerina/lib/langlibs/go/lang.__internal"
	_ "github.com/ballerina-nutcracker/ballerina/lib/langlibs/go/lang.array"
	_ "github.com/ballerina-nutcracker/ballerina/lib/langlibs/go/lang.boolean"
	_ "github.com/ballerina-nutcracker/ballerina/lib/langlibs/go/lang.decimal"
	_ "github.com/ballerina-nutcracker/ballerina/lib/langlibs/go/lang.error"
	_ "github.com/ballerina-nutcracker/ballerina/lib/langlibs/go/lang.float"
	_ "github.com/ballerina-nutcracker/ballerina/lib/langlibs/go/lang.int"
	_ "github.com/ballerina-nutcracker/ballerina/lib/langlibs/go/lang.map"
	_ "github.com/ballerina-nutcracker/ballerina/lib/langlibs/go/lang.runtime"
	_ "github.com/ballerina-nutcracker/ballerina/lib/langlibs/go/lang.string"
	_ "github.com/ballerina-nutcracker/ballerina/lib/langlibs/go/lang.value"
	_ "github.com/ballerina-nutcracker/ballerina/lib/langlibs/go/lang.xml"
	"github.com/ballerina-nutcracker/ballerina/lib/stdlibs"
	_ "github.com/ballerina-nutcracker/ballerina/lib/stdlibs/ballerina/io/0.0.1/go1.27/native"
	"github.com/ballerina-nutcracker/ballerina/platform/pal"
	"github.com/ballerina-nutcracker/ballerina/projects"
	balruntime "github.com/ballerina-nutcracker/ballerina/runtime"
	"github.com/ballerina-nutcracker/ballerina/tools/diagnostics"
)

type execution struct {
	mu       sync.Mutex
	request  Request
	emit     func(Event)
	terminal bool
}

func (r *execution) send(e Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.terminal {
		return
	}
	r.terminal = e.Type == "terminal"
	e.RunID = r.request.RunID
	r.emit(e)
}
func (r *execution) fail(reason, message string) {
	r.send(Event{Type: "terminal", Status: "failed", Reason: reason, Message: message})
}
func (r *execution) diagnostics(d projects.DiagnosticResult, env *diagnostics.DiagnosticEnv) bool {
	for _, diagnostic := range d.Diagnostics() {
		location := diagnostic.Location()
		where := ""
		if !diagnostics.IsLocationEmpty(location) {
			where = env.FileName(location)
			if diagnostics.LocationHasSource(location) {
				where = fmt.Sprintf("%s:%d:%d", where, env.StartLine(location)+1, env.StartColumn(location)+1)
			}
			where += " "
		}
		text := fmt.Sprintf("%s %s%s\n", diagnostic.DiagnosticInfo().Severity().String(), where, diagnostic.Message())
		r.send(Event{Type: "output", Stream: "stderr", Text: text})
	}
	return d.HasErrors()
}

// Run emits exactly one terminal event after all output. It is synchronous and
// owns every compiler and runtime object it creates. A browser host must call it
// in a fresh, disposable worker, never on the editor LS's event loop.
func Run(request Request, emit func(Event)) {
	r := &execution{request: request, emit: emit}
	defer func() {
		if p := recover(); p != nil {
			reason := "worker"
			if _, ok := p.(capabilityError); ok {
				reason = "unsupported-capability"
			}
			r.fail(reason, fmt.Sprintf("runner failure: %v", p))
		}
	}()
	r.run()
}

func (r *execution) run() {
	if err := r.request.validateEnvelope(); err != nil {
		r.fail("protocol", err.Error())
		return
	}
	s, err := newSnapshot(r.request.Files)
	if err != nil {
		r.fail("invalid-target", err.Error())
		return
	}
	files, entry, err := s.target(r.request.Target)
	if err != nil {
		r.fail("invalid-target", err.Error())
		return
	}
	loaded, err := projects.Load(files, entry, projects.ProjectLoadConfig{Repositories: []projects.Repository{projects.NewFileSystemRepository(stdlibs.FS, ".")}, BallerinaEnvFs: snapshot{}})
	if err != nil {
		r.fail("load", err.Error())
		return
	}
	if r.diagnostics(loaded.Diagnostics(), diagnostics.NewDiagnosticEnv()) {
		r.fail("load", "project loading contains errors")
		return
	}
	project := loaded.Project()
	if project == nil {
		r.fail("load", "no project loaded")
		return
	}
	if project.Kind() != projects.ProjectKindBuild && project.Kind() != projects.ProjectKindSingleFile {
		r.fail("invalid-target", "only source packages and standalone files are runnable")
		return
	}
	if project.CurrentPackage() == nil {
		r.fail("load", "no package loaded")
		return
	}
	if err := checkCapabilities(project.CurrentPackage()); err != nil {
		r.fail("unsupported-capability", err.Error())
		return
	}
	if err := checkMain(project.CurrentPackage()); err != nil {
		r.fail("invalid-target", err.Error())
		return
	}
	compilation := project.CurrentPackage().Compilation()
	if compilation == nil {
		r.fail("compile", "no compilation produced")
		return
	}
	if r.diagnostics(compilation.DiagnosticResult(), compilation.DiagnosticEnv()) {
		r.fail("compile", "compilation contains errors")
		return
	}
	if err := checkGraph(project.CurrentPackage()); err != nil {
		r.fail("unsupported-capability", err.Error())
		return
	}
	backend := projects.NewBallerinaBackend(compilation)
	if backend == nil {
		r.fail("compile", "no backend produced")
		return
	}
	if r.diagnostics(backend.DiagnosticResult(), compilation.DiagnosticEnv()) {
		r.fail("compile", "BIR generation failed")
		return
	}
	packages := backend.BIRPackages()
	if len(packages) == 0 {
		r.fail("compile", "no BIR packages produced")
		return
	}
	if err := checkBIR(backend.BIR(), packages); err != nil {
		r.fail("invalid-target", err.Error())
		return
	}
	signals := make(chan pal.Signal)
	platform := newPlatform(func(stream, text string) { r.send(Event{Type: "output", Stream: stream, Text: text}) }, signals)
	rt := balruntime.NewRuntime(platform, project.Environment().TypeEnv())
	var initErr error
	for _, pkg := range packages {
		if initErr = rt.Init(*pkg); initErr != nil {
			break
		}
	}
	rt.Listen()
	code := <-rt.ExitStatus
	close(signals)
	if initErr != nil {
		r.send(Event{Type: "terminal", Status: "failed", Reason: "runtime", Message: initErr.Error(), ExitCode: &code})
		return
	}
	if code != 0 {
		r.send(Event{Type: "terminal", Status: "failed", Reason: "runtime", Message: fmt.Sprintf("exit: %d", code), ExitCode: &code})
		return
	}
	r.send(Event{Type: "terminal", Status: "completed", Message: "execution completed", ExitCode: &code})
}

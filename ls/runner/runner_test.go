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
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

type fixture struct {
	Request Request  `json:"request"`
	Status  string   `json:"status"`
	Reason  string   `json:"reason"`
	Stdout  string   `json:"stdout"`
	Stderr  string   `json:"stderr"`
	Message string   `json:"message"`
	Streams []string `json:"streams"`
}

func TestServiceFailureIsNotRuntimeSuccess(t *testing.T) {
	data, err := os.ReadFile("testdata/compile-error.json")
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	terminals := 0
	Run(f.Request, func(e Event) {
		if e.Type == "output" {
			panic("diagnostic sink failed")
		}
		terminals++
		if e.Status != "failed" || e.Reason != "worker" || !strings.Contains(e.Message, "diagnostic sink failed") {
			t.Errorf("service failure misreported: %+v", e)
		}
	})
	if terminals != 1 {
		t.Fatalf("terminal count: %d", terminals)
	}
}

func TestFailureFinalizesRuntime(t *testing.T) {
	data, err := os.ReadFile("testdata/standalone.json")
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	Run(f.Request, func(Event) {})
	time.Sleep(10 * time.Millisecond)
	before := runtime.NumGoroutine()
	for range 5 {
		terminals := 0
		Run(f.Request, func(e Event) {
			if e.Type == "output" {
				panic("output sink failed")
			}
			terminals++
			if e.Status != "failed" || e.Reason != "runtime" || !strings.Contains(e.Message, "output sink failed") {
				t.Errorf("failure became success: %+v", e)
			}
		})
		if terminals != 1 {
			t.Fatalf("terminal count: %d", terminals)
		}
	}
	deadline := time.Now().Add(time.Second)
	for runtime.NumGoroutine() > before+1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > before+1 {
		t.Fatalf("runtime signal listeners leaked after recovered failure: before=%d after=%d", before, after)
	}
}

func TestFixtures(t *testing.T) {
	paths, err := filepath.Glob("testdata/*.json")
	if err != nil || len(paths) == 0 {
		t.Fatalf("fixtures: %v", err)
	}
	for _, path := range paths {
		t.Run(strings.TrimSuffix(filepath.Base(path), ".json"), func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var f fixture
			if err := json.Unmarshal(data, &f); err != nil {
				t.Fatal(err)
			}
			for range 2 { // Every invocation must own a fresh type environment and runtime.
				var events []Event
				Run(f.Request, func(e Event) { events = append(events, e) })
				var stdout, stderr strings.Builder
				var streams []string
				terminals := 0
				for i, e := range events {
					if e.RunID != f.Request.RunID {
						t.Fatalf("wrong run ID: %+v", e)
					}
					switch e.Type {
					case "output":
						if len(streams) == 0 || streams[len(streams)-1] != e.Stream {
							streams = append(streams, e.Stream)
						}
						if terminals != 0 {
							t.Fatal("output after terminal")
						}
						switch e.Stream {
						case "stdout":
							stdout.WriteString(e.Text)
						case "stderr":
							stderr.WriteString(e.Text)
						default:
							t.Fatalf("bad stream: %+v", e)
						}
					case "terminal":
						terminals++
						if i != len(events)-1 || e.Status != f.Status || e.Reason != f.Reason || !strings.Contains(e.Message, f.Message) {
							t.Fatalf("terminal: %+v; events: %+v", e, events)
						}
						if e.Status == "completed" && (e.ExitCode == nil || *e.ExitCode != 0) {
							t.Fatalf("success without zero exit: %+v", e)
						}
					default:
						t.Fatalf("unknown event: %+v", e)
					}
				}
				if f.Streams != nil && !slices.Equal(streams, f.Streams) {
					t.Fatalf("stream order: got %v want %v", streams, f.Streams)
				}
				if terminals != 1 || stdout.String() != f.Stdout || !strings.Contains(stderr.String(), f.Stderr) {
					t.Fatalf("terminals=%d stdout=%q stderr=%q", terminals, stdout.String(), stderr.String())
				}
			}
		})
	}
}

//go:build js && wasm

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

package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"syscall/js"
	"testing"
	"time"

	"github.com/ballerina-nutcracker/ballerina/ls/runner"
)

func startJSON(source string) string {
	data, _ := json.Marshal(runner.Request{Type: "start", Version: 1, RunID: "bridge", Target: runner.Target{Kind: "single-file", EntryPath: "main.bal"}, Files: []runner.File{{Path: "main.bal", Content: source}}})
	return string(data)
}

func TestReadyAndAsyncSingleStart(t *testing.T) {
	ready := false
	onReady := js.FuncOf(func(js.Value, []js.Value) any {
		ready = js.Global().Get("ballerinaRunnerStart").Type() == js.TypeFunction
		return nil
	})
	defer onReady.Release()
	js.Global().Set("onBallerinaRunnerReady", onReady)
	api := registerRunner()
	defer api.Release()
	if !ready {
		t.Fatal("ready before API registration")
	}
	invalidEmit := js.FuncOf(func(js.Value, []js.Value) any { return nil })
	defer invalidEmit.Release()
	for _, args := range [][]any{nil, {"{}"}, {"{}", 42}, {`{"type":"start","version":2}`, invalidEmit}} {
		if result := api.Invoke(args...); result.Type() != js.TypeString {
			t.Fatal("accepted malformed start")
		}
	}
	returned := false
	terminals := 0
	var text strings.Builder
	done := make(chan struct{})
	emit := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if !returned {
			t.Error("execution held the JS start callback")
		}
		var event runner.Event
		if err := json.Unmarshal([]byte(args[0].String()), &event); err != nil {
			t.Error(err)
			return nil
		}
		if event.Type == "output" {
			text.WriteString(event.Text)
		}
		if event.Type == "terminal" {
			terminals++
			if event.Status != "completed" {
				t.Errorf("terminal: %+v", event)
			}
			if terminals == 1 {
				close(done)
			}
		}
		return nil
	})
	defer emit.Release()
	payload := startJSON(`import ballerina/io; public function main() {io:println("bridge 🦀");}`)
	if result := api.Invoke(payload, emit); !result.IsNull() {
		t.Fatalf("start rejected: %v", result)
	}
	returned = true
	if result := api.Invoke(payload, emit); result.Type() != js.TypeString {
		t.Fatal("accepted a second start")
	}
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("no terminal event")
	}
	time.Sleep(10 * time.Millisecond)
	if terminals != 1 || text.String() != "bridge 🦀\n" {
		t.Fatalf("terminal=%d text=%q", terminals, text.String())
	}
}

func TestBridgeCallbackFailure(t *testing.T) {
	callback := js.Global().Get("Function").New("event", "throw new Error('host callback failed')")
	for _, source := range []string{`public function main() {}`, `import ballerina/io; public function main() {io:println("output");}`, `public function main() {int x="bad";_ = x;}`} {
		request, err := runner.DecodeStart(startJSON(source))
		if err != nil {
			t.Fatal(err)
		}
		if err := execute(request, callback); err == nil || !strings.Contains(err.Error(), "host callback failed") {
			t.Fatalf("bridge failure became success: %v", err)
		}
	}
}

func TestPromiseOutputAcceptance(t *testing.T) {
	state := js.ValueOf(map[string]any{"pending": 0, "maximum": 0, "accepted": []any{}, "seen": []any{}})
	emit := js.Global().Get("Function").New("state", `return eventJSON => {
  const event = JSON.parse(eventJSON);
  const marker = event.type === 'output' ? event.stream + ':' + event.text : event.status;
  state.seen.push(marker);
  state.pending++;
  state.maximum = Math.max(state.maximum, state.pending);
  return new Promise(resolve => setTimeout(() => {
   state.accepted.push(marker);
   state.pending--;
   resolve();
  }, 10));
 };`).Invoke(state)
	request, err := runner.DecodeStart(startJSON(`import ballerina/io; public function main() {io:print("first");io:fprint(io:stderr,"second");io:print("tail");}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := execute(request, emit); err != nil {
		t.Fatal(err)
	}
	if pending := state.Get("pending").Int(); pending != 0 {
		t.Errorf("execution returned before asynchronous acceptance: pending=%d", pending)
	}
	if maximum := state.Get("maximum").Int(); maximum != 1 {
		t.Errorf("unbounded outstanding deliveries: %d", maximum)
	}
	expected := []string{"stdout:first", "stderr:second", "stdout:tail", "completed"}
	for _, key := range []string{"seen", "accepted"} {
		actual := state.Get(key)
		if actual.Length() != len(expected) {
			t.Errorf("%s: got %d events, want %d", key, actual.Length(), len(expected))
			continue
		}
		for i, want := range expected {
			if got := actual.Index(i).String(); got != want {
				t.Errorf("%s[%d]=%q, want %q", key, i, got, want)
			}
		}
	}
}

func TestPromiseDeliveryRejection(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{"output", `import ballerina/io; public function main() {io:print("first");io:print("must not execute");}`},
		{"terminal", `public function main() {}`},
		{"diagnostic", `public function main() {int x="bad";_ = x;}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, delay := range []int{0, 10} {
				t.Run(fmt.Sprint(delay), func(t *testing.T) {
					state := js.ValueOf(map[string]any{"seen": []any{}})
					emit := js.Global().Get("Function").New("state", "delay", `return eventJSON => {
    state.seen.push(JSON.parse(eventJSON));
    const promise = delay === 0 ? Promise.reject(new Error('delivery rejected')) :
     new Promise((resolve, reject) => setTimeout(() => reject(new Error('delivery rejected')), delay));
    promise.catch(() => {});
    return promise;
   };`).Invoke(state, delay)
					request, err := runner.DecodeStart(startJSON(tc.source))
					if err != nil {
						t.Fatal(err)
					}
					if err := execute(request, emit); err == nil || !strings.Contains(err.Error(), "delivery rejected") {
						t.Errorf("asynchronous delivery failure became success: %v", err)
					}
					if seen := state.Get("seen"); seen.Length() != 1 {
						t.Errorf("execution continued after rejection: %d callbacks", seen.Length())
					}
				})
			}
		})
	}
}

func TestOutputYieldsToHost(t *testing.T) {
	ticks := 0
	tick := js.FuncOf(func(js.Value, []js.Value) any { ticks++; return nil })
	defer tick.Release()
	interval := js.Global().Call("setInterval", tick, 1)
	defer js.Global().Call("clearInterval", interval)
	var stdout strings.Builder
	sawTicks := false
	firstOutputTick := -1
	emit := js.FuncOf(func(_ js.Value, args []js.Value) any {
		var e runner.Event
		if err := json.Unmarshal([]byte(args[0].String()), &e); err != nil {
			t.Error(err)
		}
		if e.Type == "output" {
			stdout.WriteString(e.Text)
			if firstOutputTick < 0 {
				firstOutputTick = ticks
			}
			if ticks > firstOutputTick {
				sawTicks = true
			}
		}
		return nil
	})
	defer emit.Release()
	request, err := runner.DecodeStart(startJSON(`import ballerina/io; public function main() {int i=0;while i<20000 {io:print("🦀");i+=1;}io:println("tail");}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := execute(request, emit.Value); err != nil {
		t.Fatal(err)
	}
	if !sawTicks || stdout.String() != strings.Repeat("🦀", 20000)+"tail\n" {
		t.Fatalf("output did not yield or lost final tail: ticks=%d bytes=%d", ticks, stdout.Len())
	}
}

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
	"syscall/js"
	"time"

	"github.com/ballerina-nutcracker/ballerina/ls/runner"
)

func rejectedDelivery(reason js.Value) (err error) {
	err = fmt.Errorf("asynchronous runner delivery rejected")
	defer func() { _ = recover() }()
	return fmt.Errorf("asynchronous runner delivery rejected: %s", js.Global().Get("String").Invoke(reason).String())
}

// awaitDelivery holds at most one Promise checkpoint; void callbacks stay synchronous.
func awaitDelivery(result js.Value) error {
	if result.IsNull() || (result.Type() != js.TypeObject && result.Type() != js.TypeFunction) || result.Get("then").Type() != js.TypeFunction {
		return nil
	}
	settled := make(chan error, 1)
	fulfilled := js.FuncOf(func(js.Value, []js.Value) any { settled <- nil; return nil })
	defer fulfilled.Release()
	rejected := js.FuncOf(func(_ js.Value, args []js.Value) any { settled <- rejectedDelivery(args[0]); return nil })
	defer rejected.Release()
	js.Global().Get("Promise").Call("resolve", result).Call("then", fulfilled, rejected)
	return <-settled
}

func execute(request runner.Request, emit js.Value) error {
	var bridgeErr error
	runner.Run(request, func(event runner.Event) {
		if bridgeErr != nil {
			return
		}
		defer func() {
			if p := recover(); p != nil {
				bridgeErr = fmt.Errorf("runner bridge: %v", p)
				panic(bridgeErr)
			}
		}()
		data, err := json.Marshal(event)
		if err != nil {
			panic(err)
		}
		if err := awaitDelivery(emit.Invoke(string(data))); err != nil {
			panic(err)
		}
	})
	return bridgeErr
}

func registerRunner() js.Func {
	started := false
	api := js.FuncOf(func(_ js.Value, args []js.Value) (result any) {
		defer func() {
			if p := recover(); p != nil {
				result = fmt.Sprintf("runner protocol: %v", p)
			}
		}()
		if started {
			return "runner already started; create a fresh worker"
		}
		if len(args) != 2 || args[0].Type() != js.TypeString || args[1].Type() != js.TypeFunction {
			return "ballerinaRunnerStart expects requestJSON and emit"
		}
		request, err := runner.DecodeStart(args[0].String())
		if err != nil {
			return err.Error()
		}
		emit := args[1]
		started = true
		go func() {
			// Return the JS callback before compiling or interpreting any source.
			time.Sleep(time.Millisecond)
			if err := execute(request, emit); err != nil {
				panic(err)
			}
		}()
		return nil
	})
	js.Global().Set("ballerinaRunnerStart", api)
	if ready := js.Global().Get("onBallerinaRunnerReady"); ready.Type() == js.TypeFunction {
		ready.Invoke()
	}
	return api
}

func main() {
	registerRunner()
	select {}
}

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
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestForbiddenPAL(t *testing.T) {
	p := newPlatform(func(string, string) { t.Fatal("forbidden PAL wrote output") }, nil)
	for _, group := range []any{p.FS, p.OS, p.HTTP, p.Net} {
		v := reflect.ValueOf(group)
		for i := 0; i < v.NumField(); i++ {
			t.Run(v.Type().Name()+"/"+v.Type().Field(i).Name, func(t *testing.T) {
				fn := v.Field(i)
				if fn.IsNil() {
					t.Fatal("forbidden operation has nil callback")
				}
				args := make([]reflect.Value, fn.Type().NumIn())
				for j := range args {
					args[j] = reflect.Zero(fn.Type().In(j))
				}
				defer func() {
					if p := recover(); p != nil && !strings.Contains(fmt.Sprint(p), "unsupported capability") {
						t.Fatalf("unexpected panic: %v", p)
					}
				}()
				results := fn.Call(args)
				if len(results) == 0 {
					t.Fatal("forbidden operation succeeded")
				}
				err, ok := results[len(results)-1].Interface().(error)
				if !ok || !strings.Contains(err.Error(), "unsupported capability") {
					t.Fatalf("forbidden operation succeeded: %v", results)
				}
			})
		}
	}
}

func TestOutputChunks(t *testing.T) {
	text := strings.Repeat("🦀a", 40_000)
	var got strings.Builder
	calls := 0
	p := newPlatform(func(stream, text string) {
		calls++
		if stream != "stdout" || len(text) > 64*1024 || !utf8.ValidString(text) {
			t.Fatalf("invalid chunk: stream=%s bytes=%d", stream, len(text))
		}
		got.WriteString(text)
	}, nil)
	n, err := p.IO.Stdout([]byte(text))
	if err != nil || n != len(text) || got.String() != text || calls < 3 {
		t.Fatalf("output changed: bytes=%d err=%v calls=%d", n, err, calls)
	}
}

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
	"strings"
	"testing"
)

func TestDecodeStart(t *testing.T) {
	valid := `{"type":"start","runId":"id","version":1,"target":{"kind":"single-file","entryPath":"main.bal"},"files":[{"path":"main.bal","content":""}]}`
	if _, err := DecodeStart(valid); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{
		`null`, `{}`, `[]`, valid + ` {}`, valid + ` garbage`,
		strings.Replace(valid, `"version":1`, `"version":2`, 1),
		strings.Replace(valid, `"runId":"id"`, `"runId":null`, 1),
		strings.Replace(valid, `"content":""`, `"content":null`, 1),
		strings.Replace(valid, `"content":""`, `"unknown":""`, 1),
		strings.Replace(valid, `"files":[{"path":"main.bal","content":""}]`, `"files":null`, 1),
		strings.Replace(valid, `"entryPath":"main.bal"`, `"entryPath":"main.bal","wasm":true`, 1),
		strings.Replace(valid, `"content":""`, `"content":"`+string([]byte{0xff})+`"`, 1),
	} {
		if _, err := DecodeStart(input); err == nil {
			t.Errorf("accepted malformed envelope: %s", input)
		}
	}
}

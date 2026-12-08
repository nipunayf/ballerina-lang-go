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

// Package runner compiles immutable saved snapshots independently of the editor LS.
// Cancellation is owned by the host, which terminates the execution worker.
package runner

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// Version is the runner wire protocol version, independent of LSP.
const Version = 1

// Request is the start envelope passed to ballerinaRunnerStart as JSON.
type Request struct {
	Type    string `json:"type"`
	RunID   string `json:"runId"`
	Version int    `json:"version"`
	Target  Target `json:"target"`
	Files   []File `json:"files"`
}

type Target struct {
	Kind      string `json:"kind"`
	EntryPath string `json:"entryPath"`
}

type File struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// DecodeStart rejects malformed or incompatible bridge requests before acceptance.
func DecodeStart(data string) (Request, error) {
	var wire struct {
		Type    string `json:"type"`
		RunID   string `json:"runId"`
		Version int    `json:"version"`
		Target  Target `json:"target"`
		Files   []struct {
			Path    *string `json:"path"`
			Content *string `json:"content"`
		} `json:"files"`
	}
	if !utf8.ValidString(data) {
		return Request{}, fmt.Errorf("protocol: request is not UTF-8")
	}
	decoder := json.NewDecoder(strings.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return Request{}, fmt.Errorf("protocol: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return Request{}, fmt.Errorf("protocol: expected one start envelope")
	}
	request := Request{Type: wire.Type, RunID: wire.RunID, Version: wire.Version, Target: wire.Target, Files: make([]File, 0, len(wire.Files))}
	if wire.Files == nil {
		return Request{}, fmt.Errorf("protocol: files must be an array")
	}
	for _, f := range wire.Files {
		if f.Path == nil || f.Content == nil {
			return Request{}, fmt.Errorf("protocol: files require path and UTF-8 content")
		}
		request.Files = append(request.Files, File{Path: *f.Path, Content: *f.Content})
	}
	if err := request.validateEnvelope(); err != nil {
		return Request{}, err
	}
	return request, nil
}

func (r Request) validateEnvelope() error {
	if r.Type != "start" || r.Version != Version || strings.TrimSpace(r.RunID) == "" || r.Files == nil {
		return fmt.Errorf("protocol: expected start, version %d, a runId and files", Version)
	}
	if r.Target.Kind == "" || r.Target.EntryPath == "" {
		return fmt.Errorf("protocol: target requires kind and entryPath")
	}
	return nil
}

// Event is a logical Go event. The JS worker adds output batching, sequence
// numbers and drop accounting; it handles ready, bootstrap and acknowledgements.
type Event struct {
	Type     string `json:"type"`
	RunID    string `json:"runId"`
	Stream   string `json:"stream,omitempty"`
	Text     string `json:"text,omitempty"`
	Status   string `json:"status,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Message  string `json:"message,omitempty"`
	ExitCode *uint8 `json:"exitCode,omitempty"`
}

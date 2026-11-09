// Copyright (c) 2026, WSO2 LLC. (http://www.wso2.com).
//
// WSO2 LLC licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except in compliance
// with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package server

import (
	"context"
	"encoding/json"
	"regexp"

	"github.com/ballerina-nutcracker/ballerina/ls/core/completion"
	"github.com/ballerina-nutcracker/ballerina/ls/core/workspace"
	"github.com/ballerina-nutcracker/ballerina/ls/protocol"
)

func (s *Server) handleCompletion(ctx context.Context, message protocol.Message) trackedResult {
	var params protocol.CompletionParams
	if json.Unmarshal(message.Params, &params) != nil {
		return trackedResult{}
	}
	docURI, err := workspace.NewFileURI(params.TextDocument.URI)
	if err != nil {
		return trackedResult{}
	}
	text, ok := s.projects.DocumentText(docURI)
	if !ok {
		return trackedResult{result: []protocol.CompletionItem{}, handled: true}
	}
	offset, _ := utf16Offset(text, params.Position, true)
	items, err := s.completion.Complete(ctx, completion.Request{
		URI:    docURI,
		Text:   text,
		Offset: offset,
	})
	if err != nil {
		if ctx.Err() != nil {
			return trackedResult{err: &protocol.RPCError{Code: rpcRequestCancelled, Message: "request cancelled"}, handled: true}
		}
		return trackedResult{err: &protocol.RPCError{Code: rpcInternalError, Message: "completion failed"}, handled: true}
	}
	if !s.snippetSupport {
		downgradeSnippetItems(items)
	}
	return trackedResult{result: items, handled: true}
}

var (
	snippetPlaceholderWithText = regexp.MustCompile(`\$\{\d+:([^{}]*)\}`)
	snippetTabStop             = regexp.MustCompile(`\$\{\d+\}`)
)

// Only ${n:text} placeholders without braces in text and ${n} tab stops are handled.
func downgradeSnippetItems(items []protocol.CompletionItem) {
	for i := range items {
		item := &items[i]
		if format, ok := item.InsertTextFormat.Value(); !ok || format != protocol.InsertTextFormatSnippet {
			continue
		}
		if text, ok := item.InsertText.Value(); ok {
			text = snippetPlaceholderWithText.ReplaceAllString(text, "$1")
			item.InsertText = protocol.NewOptional(snippetTabStop.ReplaceAllString(text, ""))
		}
		item.InsertTextFormat = protocol.Optional[protocol.InsertTextFormat]{}
	}
}

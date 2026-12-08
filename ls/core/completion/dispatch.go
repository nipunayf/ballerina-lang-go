// Copyright (c) 2026, WSO2 LLC. (http://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package completion

import (
	"github.com/ballerina-nutcracker/ballerina/ast"
	"github.com/ballerina-nutcracker/ballerina/ls/core/compile"
	"github.com/ballerina-nutcracker/ballerina/ls/protocol"
)

type handler struct {
	syntaxOnly bool
	name       string
	match      func(*cursor) (any, bool)
	build      func(*cursor, any) []protocol.CompletionItem
}

// The first match wins, even when it yields no candidates.
var handlers = []handler{
	typeDefinitionHandler,
	enumDeclarationHandler,
	functionDefinitionHandler,
	moduleHandler,
	blockHandler,
	lexicalHandler,
}

func dispatch(c *cursor) []protocol.CompletionItem {
	for _, h := range handlers {
		if !h.syntaxOnly && c.sm.Stage() < compile.StageLocalTypeResolved {
			continue
		}
		if h.name == moduleHandler.name && insideRecoveredEnumBody(c) {
			continue
		}
		if ctx, ok := h.match(c); ok {
			return h.build(c, ctx)
		}
	}
	return emptyItems
}

func insideRecoveredEnumBody(c *cursor) bool {
	for _, node := range c.chain {
		enum, ok := node.(*ast.BLangBadTopLevelNode)
		if !ok || enum.RecoveredKind() != ast.BadTopLevelNodeEnum {
			continue
		}
		// The cursor chain is already restricted to the request's file.
		position := enum.GetPosition()
		var open, close ast.Location
		openCount, closeCount := 0, 0
		for _, token := range enum.RecoveredTokens() {
			switch token.Text() {
			case "{":
				open = token.GetPosition()
				openCount++
			case "}":
				close = token.GetPosition()
				closeCount++
			}
		}
		if openCount != 1 || closeCount != 1 {
			continue
		}
		if position.FileIndex() <= 0 || open.FileIndex() != position.FileIndex() || close.FileIndex() != position.FileIndex() ||
			open.StartOffset() < 0 || open.EndOffset()-open.StartOffset() != 1 ||
			close.StartOffset() < 0 || close.EndOffset()-close.StartOffset() != 1 || close.EndOffset() > len(c.req.Text) ||
			open.EndOffset() > close.StartOffset() {
			continue
		}
		if open.EndOffset() <= c.req.Offset && c.req.Offset <= close.StartOffset() {
			return true
		}
	}
	return false
}

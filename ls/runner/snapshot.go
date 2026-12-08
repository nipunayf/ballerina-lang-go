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
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ballerina-nutcracker/ballerina/common/tomlparser"
)

type snapshot map[string]snapshotNode

type snapshotNode struct {
	name, content string
	dir           bool
}

func (n snapshotNode) Name() string       { return path.Base(n.name) }
func (n snapshotNode) Size() int64        { return int64(len(n.content)) }
func (n snapshotNode) ModTime() time.Time { return time.Time{} }
func (n snapshotNode) IsDir() bool        { return n.dir }
func (n snapshotNode) Sys() any           { return nil }
func (n snapshotNode) Mode() fs.FileMode {
	if n.dir {
		return fs.ModeDir | 0555
	}
	return 0444
}

func newSnapshot(files []File) (snapshot, error) {
	s := snapshot{".": {name: ".", dir: true}}
	for _, f := range files {
		if !validPath(f.Path) || f.Path == "." || !utf8.ValidString(f.Content) {
			return nil, fmt.Errorf("invalid snapshot file %q", f.Path)
		}
		if _, ok := s[f.Path]; ok {
			return nil, fmt.Errorf("duplicate or file-directory collision: %s", f.Path)
		}
		s[f.Path] = snapshotNode{name: f.Path, content: f.Content}
		for dir := path.Dir(f.Path); dir != "."; dir = path.Dir(dir) {
			if n, ok := s[dir]; ok && !n.dir {
				return nil, fmt.Errorf("file-directory collision: %s", dir)
			}
			s[dir] = snapshotNode{name: dir, dir: true}
		}
	}
	return s, nil
}

func validPath(p string) bool {
	if !fs.ValidPath(p) || strings.ContainsAny(p, "\\\x00:") {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".ballerina" || part == "target" || part == "build" || part == "repositories" {
			return false
		}
	}
	return true
}

func (s snapshot) target(target Target) (fs.FS, string, error) {
	if !validPath(target.EntryPath) {
		return nil, "", fmt.Errorf("invalid target path %q", target.EntryPath)
	}
	node, ok := s[target.EntryPath]
	if !ok {
		return nil, "", fmt.Errorf("target does not exist: %s", target.EntryPath)
	}
	switch target.Kind {
	case "single-file":
		if node.dir || path.Ext(target.EntryPath) != ".bal" {
			return nil, "", fmt.Errorf("single-file target must be a .bal file")
		}
		files := 0
		for _, n := range s {
			if !n.dir {
				files++
			}
		}
		if files != 1 {
			return nil, "", fmt.Errorf("standalone snapshot must contain only its selected file")
		}
		return s, target.EntryPath, nil
	case "package":
		if !node.dir {
			return nil, "", fmt.Errorf("package target must be its owning directory, not a member file")
		}
		for name := range s {
			if target.EntryPath != "." && name != "." && name != target.EntryPath && !strings.HasPrefix(name, target.EntryPath+"/") && !strings.HasPrefix(target.EntryPath, name+"/") {
				return nil, "", fmt.Errorf("snapshot file outside selected package: %s", name)
			}
		}
		for _, marker := range []string{"Bala.toml", "package.json"} {
			if _, ok := s[path.Join(target.EntryPath, marker)]; ok {
				return nil, "", fmt.Errorf("bala roots are not runnable")
			}
		}
		manifest := path.Join(target.EntryPath, "Ballerina.toml")
		if n, ok := s[manifest]; !ok || n.dir {
			return nil, "", fmt.Errorf("package target requires Ballerina.toml")
		}
		if toml, err := tomlparser.Read(s, manifest); err == nil {
			if _, workspace := toml.GetTable("workspace"); workspace {
				return nil, "", fmt.Errorf("workspace roots are not runnable; select one owning package")
			}
		}
		sub, err := fs.Sub(s, target.EntryPath)
		return sub, ".", err
	default:
		return nil, "", fmt.Errorf("unsupported target kind %q", target.Kind)
	}
}

func (s snapshot) Open(name string) (fs.File, error) {
	n, ok := s[name]
	if !fs.ValidPath(name) || !ok {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	f := &snapshotFile{Reader: strings.NewReader(n.content), node: n}
	if n.dir {
		for key, child := range s {
			if key != name && path.Dir(key) == name {
				f.entries = append(f.entries, fs.FileInfoToDirEntry(child))
			}
		}
		slices.SortFunc(f.entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	}
	return f, nil
}

type snapshotFile struct {
	*strings.Reader
	node    snapshotNode
	entries []fs.DirEntry
	offset  int
}

func (f *snapshotFile) Stat() (fs.FileInfo, error) { return f.node, nil }
func (f *snapshotFile) Close() error               { return nil }
func (f *snapshotFile) ReadDir(n int) ([]fs.DirEntry, error) {
	if !f.node.dir {
		return nil, fs.ErrInvalid
	}
	if n > 0 && f.offset >= len(f.entries) {
		return nil, io.EOF
	}
	end := len(f.entries)
	if n > 0 && n < end-f.offset {
		end = f.offset + n
	}
	entries := f.entries[f.offset:end]
	f.offset = end
	return entries, nil
}

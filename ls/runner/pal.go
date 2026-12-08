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
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ballerina-nutcracker/ballerina/platform/pal"
)

type capabilityError string

func (e capabilityError) Error() string { return "unsupported capability: " + string(e) }

const outputChunkBytes = 64 * 1024

func newPlatform(output func(string, string), signals <-chan pal.Signal) pal.Platform {
	start := time.Now()
	var mu sync.Mutex
	yielded := start
	bytesSinceYield := 0
	write := func(stream string, p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		text := strings.ToValidUTF8(string(p), "�")
		for len(text) > 0 {
			end := min(len(text), outputChunkBytes)
			for end < len(text) && !utf8.RuneStart(text[end]) {
				end--
			}
			output(stream, text[:end])
			text = text[end:]
			bytesSinceYield += end
			if bytesSinceYield >= outputChunkBytes || time.Since(yielded) >= 8*time.Millisecond {
				// A timer yield returns control to the JS worker, unlike Gosched. This
				// lets it batch output and receive acknowledgements during interpretation.
				time.Sleep(time.Millisecond)
				yielded = time.Now()
				bytesSinceYield = 0
			}
		}
		return len(p), nil
	}
	fsErr := capabilityError("runtime filesystem access")
	osErr := capabilityError("environment and subprocess access")
	netErr := capabilityError("networking and listeners")
	denyPath := func(string) error { return fsErr }
	denyPair := func(string, string) error { return fsErr }
	denyWrite := func(string, []byte) error { return fsErr }
	denyStat := func(string) (*pal.FileInfo, error) { return nil, fsErr }
	denyTemp := func(string, string, string) (string, error) { return "", fsErr }
	denyString := func() string { panic(osErr) }
	return pal.Platform{
		IO: pal.IO{
			Stdout: func(p []byte) (int, error) { return write("stdout", p) },
			Stderr: func(p []byte) (int, error) { return write("stderr", p) },
		},
		FS: pal.FS{
			ReadFile:  func(string) ([]byte, error) { return nil, fsErr },
			WriteFile: denyWrite, AppendFile: denyWrite,
			OpenReadable: func(string) (io.ReadCloser, error) { return nil, fsErr },
			OpenWritable: func(string, bool) (io.WriteCloser, error) { return nil, fsErr },
			Getwd:        func() (string, error) { return "", fsErr },
			Abs:          func(string) (string, error) { return "", fsErr },
			Mkdir:        denyPath, MkdirAll: denyPath, Remove: denyPath, RemoveAll: denyPath, Rename: denyPair, CreateFile: denyPath,
			Stat: denyStat, Lstat: denyStat,
			ReadDir:    func(string) ([]pal.FileInfo, error) { return nil, fsErr },
			Copy:       func(string, string, pal.CopyOptions) error { return fsErr },
			CreateTemp: denyTemp, CreateTempDir: denyTemp,
			Readlink: func(string) (string, error) { return "", fsErr },
			Watch:    func(string, bool, pal.WatchHandler) (pal.WatchHandle, error) { return nil, fsErr },
		},
		OS: pal.OS{
			GetEnv: func(string) string { panic(osErr) }, GetUsername: denyString, GetUserHome: denyString,
			SetEnv: func(string, string) error { return osErr }, UnsetEnv: func(string) error { return osErr },
			ListEnv: func() map[string]string { panic(osErr) },
			Exec:    func(string, []string, map[string]string) (pal.ProcessHandle, error) { return nil, osErr },
		},
		HTTP: pal.HTTP{
			NewClient: func(pal.ClientConfig) (pal.HTTPClient, error) { return nil, netErr },
			Listen:    func(pal.ServerConfig, http.Handler) (pal.ServerHandle, error) { return nil, netErr },
		},
		Net: pal.Net{
			Dial:              func(context.Context, string, string, string, *pal.TLSConfig) (net.Conn, error) { return nil, netErr },
			Listen:            func(string, string, *pal.ServerTLSConfig) (net.Listener, error) { return nil, netErr },
			DialPacket:        func(context.Context, string, string, string) (net.Conn, error) { return nil, netErr },
			ListenPacket:      func(string, string) (net.PacketConn, error) { return nil, netErr },
			ResolvePacketAddr: func(string, string) (net.Addr, error) { return nil, netErr },
		},
		Time:    pal.Time{Now: time.Now, MonotonicNow: func() time.Duration { return time.Since(start) }, AfterFunc: func(d time.Duration, f func()) pal.Timer { return time.AfterFunc(d, f) }},
		Signals: pal.SignalSource{Signals: signals},
	}
}

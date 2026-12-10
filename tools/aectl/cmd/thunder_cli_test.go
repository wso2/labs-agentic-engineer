// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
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

package cmd

import (
	"net/url"
	"testing"
)

// The console registers its browser origin, so a console URL written with a
// trailing slash or a path must not produce a post-logout address the browser
// never sends: window.location.origin is scheme://host[:port] and nothing more.
func TestConsoleBrowserOrigin(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{name: "plain origin", raw: "https://console.example.com", want: "https://console.example.com"},
		{name: "trailing slash", raw: "https://console.example.com/", want: "https://console.example.com"},
		{name: "path", raw: "https://console.example.com/console/", want: "https://console.example.com"},
		{name: "port", raw: "http://console.localhost:8080/", want: "http://console.localhost:8080"},
		{name: "query and fragment", raw: "https://console.example.com/?x=1#y", want: "https://console.example.com"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := url.Parse(tc.raw)
			if err != nil {
				t.Fatalf("parse %q: %v", tc.raw, err)
			}
			if got := consoleBrowserOrigin(parsed); got != tc.want {
				t.Fatalf("consoleBrowserOrigin(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

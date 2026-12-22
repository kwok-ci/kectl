/*
Copyright 2024 The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package printer

import (
	"bytes"
	"strings"
	"testing"

	"github.com/kwok-ci/kectl/pkg/client"
)

func TestPrintValue(t *testing.T) {
	const (
		older = `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"older"}}`
		newer = `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"newer"}}`
	)
	tests := []struct {
		name string
		kv   *client.KeyValue
		want string
	}{
		{
			name: "deleted key prints its last value",
			kv:   &client.KeyValue{Key: []byte("/registry/configmaps/x/a"), PrevValue: []byte(older)},
			want: "older",
		},
		{
			name: "updated key prints its new value",
			kv:   &client.KeyValue{Key: []byte("/registry/configmaps/x/a"), Value: []byte(newer), PrevValue: []byte(older)},
			want: "newer",
		},
	}
	for _, tt := range tests {
		for _, output := range []string{"json", "yaml"} {
			t.Run(tt.name+"/"+output, func(t *testing.T) {
				var buf bytes.Buffer
				p, err := NewPrinter(&buf, output)
				if err != nil {
					t.Fatal(err)
				}
				if err := p.Print(tt.kv); err != nil {
					t.Fatal(err)
				}
				got := buf.String()
				if !strings.Contains(got, tt.want) || strings.Contains(got, "raw") {
					t.Errorf("Print() = %q, want the object named %q", got, tt.want)
				}
			})
		}
	}
}

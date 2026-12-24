/*
Copyright 2026 The Kubernetes Authors.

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

package cmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kwok-ci/kectl/pkg/client"
	"github.com/kwok-ci/kectl/pkg/encoding"
	"github.com/kwok-ci/kectl/pkg/scheme"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

type putClient struct {
	client.Client
	values [][]byte
}

func (c *putClient) Put(_ context.Context, _ string, value []byte, _ ...client.OpOption) error {
	c.values = append(c.values, value)
	return nil
}

// Get finds no custom resource definitions.
func (c *putClient) Get(context.Context, string, ...client.OpOption) (int64, error) {
	return 1, nil
}

func TestPutNamespace(t *testing.T) {
	const (
		unset   = `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"a"}}`
		set     = `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"a","namespace":"x"}}`
		cluster = `{"apiVersion":"v1","kind":"Node","metadata":{"name":"a"}}`
		custom  = `{"apiVersion":"example.com/v1","kind":"Foo","metadata":{"name":"a"}}`
	)
	for _, tt := range []struct {
		name      string
		object    string
		namespace string
		want      string
	}{
		{name: "unset", object: unset, want: "default"},
		{name: "unset with the flag", object: unset, namespace: "y", want: "y"},
		{name: "set", object: set, want: "x"},
		{name: "set with the flag", object: set, namespace: "x", want: "x"},
		{name: "cluster-scoped with the flag", object: cluster, namespace: "y", want: ""},
		{name: "custom resource", object: custom, want: ""},
		{name: "custom resource with the flag", object: custom, namespace: "y", want: "y"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "object.json")
			if err := os.WriteFile(path, []byte(tt.object), 0o600); err != nil {
				t.Fatal(err)
			}
			c := &putClient{}
			flags := &putFlagpole{Output: "none", Prefix: "/registry", Path: path, Namespace: tt.namespace}
			if err := putCommand(t.Context(), c, flags, nil); err != nil {
				t.Fatal(err)
			}
			if len(c.values) != 1 {
				t.Fatalf("puts = %d, want 1", len(c.values))
			}

			mediaType, err := encoding.DetectMediaType(c.values[0])
			if err != nil {
				t.Fatal(err)
			}
			_, data, err := encoding.Convert(scheme.Codecs, mediaType, encoding.JSONMediaType, c.values[0])
			if err != nil {
				t.Fatal(err)
			}
			got := metav1.PartialObjectMetadata{}
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatal(err)
			}
			if got.Namespace != tt.want {
				t.Errorf("namespace = %q, want %q", got.Namespace, tt.want)
			}
		})
	}
}

func TestDecodeToUnstructured(t *testing.T) {
	const (
		jsonA = `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"a"}}`
		jsonB = `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"b"}}`
		yamlC = "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: c\n"
		flowD = "{apiVersion: v1, kind: ConfigMap, metadata: {name: d}}\n"
		list  = `{"apiVersion":"v1","kind":"List","items":[` + jsonA + "," + jsonB + `]}`
		sep   = "\n---\n"
	)
	for _, tt := range []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "empty"},
		{name: "JSON lines", input: jsonA + "\n" + jsonB + "\n", want: "ab"},
		{name: "JSON without separator", input: jsonA + jsonB, want: "ab"},
		{name: "indented JSON", input: "{\n" + jsonA[1:] + "\n{\n" + jsonB[1:], want: "ab"},
		{name: "JSON documents", input: jsonA + sep + jsonB + sep, want: "ab"},
		{name: "JSON list", input: list, want: "ab"},
		{name: "YAML documents", input: "---\n" + yamlC + sep + flowD, want: "cd"},
		{name: "flow YAML first", input: flowD + sep + yamlC, want: "dc"},
		{name: "JSON then YAML", input: jsonA + sep + yamlC, want: "ac"},
		{name: "JSON lines then YAML", input: jsonA + "\n" + jsonB + sep + yamlC, want: "abc"},
		{name: "YAML then JSON", input: yamlC + sep + jsonA, want: "ca"},
		{name: "YAML then JSON lines", input: yamlC + sep + jsonA + "\n" + jsonB, want: "cab"},
		{name: "comments before JSON", input: "# comment\n" + jsonA + "\n" + jsonB, want: "ab"},
		{name: "separator before JSON lines", input: "---\n" + jsonA + "\n" + jsonB, want: "ab"},
		{name: "comments after JSON", input: jsonA + " # comment\n# another\n" + jsonB + "\n#", want: "ab"},
		{name: "JSON documents then JSON lines", input: jsonA + sep + jsonB + "\n" + jsonA, want: "aba"},
		{name: "JSON with an end marker", input: jsonA + "\n...\n", want: "a"},
		{name: "JSON with a commented end marker", input: jsonA + "\n... # end\n---\n" + jsonB, want: "ab"},
		{name: "JSON with a # in it", input: "{\"apiVersion\":\"v1\",\"kind\":\"ConfigMap\",\"metadata\":{\"name\":\"#\"}}\n" + jsonB, want: "#b"},
		{name: "invalid UTF-8", input: jsonA[:len(jsonA)-1] + ",\"data\":{\"k\":\"caf\xe9\"}}", wantErr: true},
		{name: "only comments", input: "# comment\n---\n# another\n---\n"},
		{name: "null", input: "null\n---\n" + jsonA, want: "a"},
		{name: "YAML after JSON without separator", input: jsonA + "\n" + yamlC, wantErr: true},
		{name: "truncated JSON", input: jsonA + "\n" + jsonB[:20], wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got string
			err := decodeToUnstructured(strings.NewReader(tt.input), func(obj *unstructured.Unstructured) error {
				got += obj.GetName()
				return nil
			})
			if (err != nil) != tt.wantErr {
				t.Errorf("err = %v, want error %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("names = %q, want %q", got, tt.want)
			}
		})
	}
}

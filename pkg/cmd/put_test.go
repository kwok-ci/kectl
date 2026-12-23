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
	"testing"

	"github.com/kwok-ci/kectl/pkg/client"
	"github.com/kwok-ci/kectl/pkg/encoding"
	"github.com/kwok-ci/kectl/pkg/scheme"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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

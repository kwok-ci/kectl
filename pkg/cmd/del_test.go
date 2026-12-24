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
	"slices"
	"testing"

	"github.com/kwok-ci/kectl/pkg/client"
)

func TestDeleteAll(t *testing.T) {
	for _, tt := range []struct {
		name    string
		flags   delFlagpole
		args    []string
		want    []string
		wantErr string
	}{
		{name: "nothing", wantErr: "--all"},
		{name: "namespace only", flags: delFlagpole{Namespace: "x"}, wantErr: "a resource is required"},
		{name: "namespace and all", flags: delFlagpole{Namespace: "x", All: true}, wantErr: "a resource is required"},
		{name: "all namespaces only", flags: delFlagpole{AllNamespace: true}, wantErr: "--all"},
		{name: "all", flags: delFlagpole{All: true}, want: []string{"/other/a"}},
		{name: "all of a resource", flags: delFlagpole{Namespace: "x", All: true}, args: []string{"configmaps"}, want: []string{"/other/a", "/registry/configmaps/y/a"}},
		{name: "all and a name", flags: delFlagpole{Namespace: "x", All: true}, args: []string{"configmaps", "a"}, wantErr: "--all"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := fakeStore{"/registry/configmaps/x/a": "{}", "/registry/configmaps/y/a": "{}", "/other/a": "{}"}
			if tt.wantErr != "" {
				tt.want = store.keys()
			}
			tt.flags.Output = "none"
			tt.flags.Prefix = "/registry"
			err := delCommand(t.Context(), newFakeClient(store), &tt.flags, tt.args)
			checkError(t, err, tt.wantErr)
			if got := store.keys(); !slices.Equal(got, tt.want) {
				t.Errorf("keys = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDeleteEmptyPrefix(t *testing.T) {
	store := fakeStore{"/registry/configmaps/x/a": "{}"}
	err := delCommand(t.Context(), newFakeClient(store), &delFlagpole{Output: "none", All: true}, nil)
	checkError(t, err, "prefix is required")
	if len(store) != 1 {
		t.Error("deleted with an empty prefix")
	}
}

type deleteClient struct {
	client.Client
	deletes int
}

func (c *deleteClient) Delete(context.Context, string, ...client.OpOption) error {
	c.deletes++
	return nil
}

func TestDeleteName(t *testing.T) {
	for _, tt := range []struct {
		name    string
		args    []string
		wantErr bool
	}{
		{name: "one object", args: []string{"configmaps", "a"}},
		{name: "every object", args: []string{"configmaps"}},
		{name: "empty name", args: []string{"configmaps", ""}, wantErr: true},
		{name: "empty name of a custom resource", args: []string{"foos.example.com", ""}, wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := &deleteClient{}
			flags := &delFlagpole{Output: "none", Prefix: "/registry", Namespace: "x"}
			err := delCommand(t.Context(), c, flags, tt.args)
			if (err != nil) != tt.wantErr {
				t.Errorf("err = %v, want error %v", err, tt.wantErr)
			}
			if deleted := c.deletes != 0; deleted == tt.wantErr {
				t.Errorf("deleted = %v, want %v", deleted, !tt.wantErr)
			}
		})
	}
}

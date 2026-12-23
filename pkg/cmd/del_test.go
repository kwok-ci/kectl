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
	"testing"

	"github.com/kwok-ci/kectl/pkg/client"
)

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

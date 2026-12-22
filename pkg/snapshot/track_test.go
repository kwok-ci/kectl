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

package snapshot

import (
	"fmt"
	"io"
	"testing"

	"github.com/kwok-ci/kectl/pkg/apis/action/v1alpha1"
	"github.com/kwok-ci/kectl/pkg/client"
	"github.com/kwok-ci/kectl/pkg/scheme"
	"github.com/kwok-ci/kectl/pkg/utils/yaml"
)

func TestRecordSameNameOfDifferentKinds(t *testing.T) {
	saver, err := NewSaver(SaveConfig{Codecs: scheme.Codecs, Scheme: scheme.Scheme, Prefix: "/registry"})
	if err != nil {
		t.Fatal(err)
	}
	value := func(kind string) []byte {
		return fmt.Appendf(nil, `{"apiVersion":"v1","kind":%q,"metadata":{"name":"same","namespace":"x"}}`, kind)
	}

	// The ConfigMap is part of the snapshot, the events follow.
	err = saver.save(yaml.NewEncoder(io.Discard), &client.KeyValue{Key: []byte("/registry/configmaps/x/same"), Value: value("ConfigMap")})
	if err != nil {
		t.Fatal(err)
	}

	for _, step := range []struct {
		name string
		kv   client.KeyValue
		want v1alpha1.PatchMethod
	}{
		{"create secret", client.KeyValue{Key: []byte("/registry/secrets/x/same"), Value: value("Secret")}, v1alpha1.PatchMethodCreate},
		{"update configmap", client.KeyValue{Key: []byte("/registry/configmaps/x/same"), Value: value("ConfigMap")}, v1alpha1.PatchMethodPatch},
		{"delete configmap", client.KeyValue{Key: []byte("/registry/configmaps/x/same"), PrevValue: value("ConfigMap")}, v1alpha1.PatchMethodDelete},
		{"update secret", client.KeyValue{Key: []byte("/registry/secrets/x/same"), Value: value("Secret")}, v1alpha1.PatchMethodPatch},
		{"recreate configmap", client.KeyValue{Key: []byte("/registry/configmaps/x/same"), Value: value("ConfigMap")}, v1alpha1.PatchMethodCreate},
	} {
		rp, err := saver.buildResourcePatch(&step.kv)
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if rp.Method != step.want {
			t.Errorf("%s: method = %q, want %q", step.name, rp.Method, step.want)
		}
	}
}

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

package customresource

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/kwok-ci/kectl/pkg/client"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/mvccpb"
	clientv3 "go.etcd.io/etcd/client/v3"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const definitions = "/registry/apiextensions.k8s.io/customresourcedefinitions/"

// fakeKV holds the definitions by key and records what is read.
type fakeKV struct {
	clientv3.KV
	definitions map[string]string
	reads       []string
}

func (kv *fakeKV) Get(_ context.Context, key string, _ ...clientv3.OpOption) (*clientv3.GetResponse, error) {
	kv.reads = append(kv.reads, strings.TrimPrefix(key, definitions))
	resp := &clientv3.GetResponse{Header: &etcdserverpb.ResponseHeader{Revision: 1}}
	for k, value := range kv.definitions {
		if k == key || key == definitions {
			resp.Kvs = append(resp.Kvs, &mvccpb.KeyValue{Key: []byte(k), Value: []byte(value)})
		}
	}
	return resp, nil
}

func TestFind(t *testing.T) {
	cache := NewCache(client.NewClient(&clientv3.Client{KV: &fakeKV{definitions: map[string]string{
		definitions + "mice.example.com":   `{"spec":{"group":"example.com","scope":"Namespaced","names":{"plural":"mice","singular":"mouse","kind":"Mouse","shortNames":["mo"]}}}`,
		definitions + "zoos.example.com":   `{"spec":{"group":"example.com","scope":"Cluster","names":{"plural":"zoos","singular":"zoo","kind":"Zoo","shortNames":["mice"]}}}`,
		definitions + "zoos.other.example": `{"spec":{"group":"other.example","scope":"Cluster","names":{"plural":"zoos","singular":"zoo","kind":"Zoo"}}}`,
		definitions + "olds.example.com":   `{"apiVersion":"apiextensions.k8s.io/v1beta1","spec":{"group":"example.com","version":"v1","scope":"Namespaced","names":{"plural":"olds","kind":"Old"},"preserveUnknownFields":true,"additionalPrinterColumns":[{"name":"A","type":"string","JSONPath":".a"}],"validation":{"openAPIV3Schema":{"type":"object"}},"conversion":{"strategy":"Webhook","webhookClientConfig":{"url":"https://x"}}}}`,
	}}}), "/registry")

	for _, tt := range []struct {
		arg     string
		want    string
		wantErr string
	}{
		{arg: "mice", want: "mice.example.com"},
		{arg: "mouse", want: "mice.example.com"},
		{arg: "Mouse", want: "mice.example.com"},
		{arg: "mo", want: "mice.example.com"},
		{arg: "mo.example.com", want: "mice.example.com"},
		{arg: "mo.other.example"},
		{arg: "cats"},
		{arg: "old", want: "olds.example.com"},
		{arg: "zoo.other.example", want: "zoos.other.example"},
		{arg: "zoo", wantErr: "zoos.example.com, zoos.other.example"},
	} {
		t.Run(tt.arg, func(t *testing.T) {
			res, err := cache.Find(t.Context(), schema.ParseGroupResource(tt.arg))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			if res != nil {
				got = res.String()
			}
			if got != tt.want {
				t.Errorf("Find() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCache(t *testing.T) {
	const (
		foo   = `{"spec":{"group":"example.com","names":{"plural":"foos","kind":"Foo"}}}`
		goose = `{"spec":{"group":"example.com","names":{"plural":"geese","kind":"Goose"}}}`
		all   = ""
	)
	kv := &fakeKV{definitions: map[string]string{
		definitions + "foos.example.com":  foo,
		definitions + "geese.example.com": goose,
	}}
	cache := NewCache(client.NewClient(&clientv3.Client{KV: kv}), "/registry")

	find := func(name string) func() (*Resource, error) {
		return func() (*Resource, error) { return cache.Find(t.Context(), schema.ParseGroupResource(name)) }
	}
	findKind := func(kind string) func() (*Resource, error) {
		return func() (*Resource, error) {
			return cache.FindKind(t.Context(), schema.GroupKind{Group: "example.com", Kind: kind})
		}
	}
	for _, step := range []struct {
		name  string
		find  func() (*Resource, error)
		want  string
		reads []string
	}{
		{name: "one definition by its name", find: find("foos.example.com"), want: "foos", reads: []string{"foos.example.com"}},
		{name: "cached", find: findKind("Foo"), want: "foos"},
		{name: "irregular plural", find: findKind("Goose"), want: "geese", reads: []string{"gooses.example.com", all}},
		{name: "everything is cached", find: find("goose"), want: "geese"},
		{name: "what does not exist is cached", find: findKind("Bar")},
		{name: "defined later", find: func() (*Resource, error) {
			kv.definitions[definitions+"bars.example.com"] = `{"spec":{"group":"example.com","names":{"plural":"bars","kind":"Bar"}}}`
			cache.Invalidate()
			return findKind("Bar")()
		}, want: "bars", reads: []string{"bars.example.com"}},
	} {
		kv.reads = nil
		res, err := step.find()
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		got := ""
		if res != nil {
			got = res.Resource
		}
		if got != step.want {
			t.Errorf("%s: got %q, want %q", step.name, got, step.want)
		}
		if !slices.Equal(kv.reads, step.reads) {
			t.Errorf("%s: reads = %q, want %q", step.name, kv.reads, step.reads)
		}
	}
}

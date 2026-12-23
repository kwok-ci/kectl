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
	"errors"
	"fmt"
	"slices"

	"github.com/kwok-ci/kectl/pkg/client"
	"github.com/kwok-ci/kectl/pkg/encoding"
	"github.com/kwok-ci/kectl/pkg/printer"
	"github.com/kwok-ci/kectl/pkg/scheme"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var errNotFound = errors.New("resource not found")

// maxUpdateAttempts is how often an update is tried if the object is changed at the same time.
const maxUpdateAttempts = 5

// store updates single objects.
type store struct {
	client  client.Client
	printer printer.Printer
	prefix  string
	// dryRun prints the objects instead of storing them.
	dryRun bool
}

func newStore(c client.Client, p printer.Printer, prefix string) *store {
	return &store{
		client:  c,
		printer: p,
		prefix:  prefix,
	}
}

// update stores the object that change returns for the stored one, which is nil if there is none.
// It is called again if the object is modified by others in the meantime, so it must not change its input.
func (s *store) update(ctx context.Context, gr schema.GroupResource, name, namespace string, change func(old *unstructured.Unstructured) (*unstructured.Unstructured, error)) error {
	var err error
	for range maxUpdateAttempts {
		err = s.tryUpdate(ctx, gr, name, namespace, change)
		if !errors.Is(err, client.ErrConflict) {
			break
		}
	}
	return err
}

func (s *store) tryUpdate(ctx context.Context, gr schema.GroupResource, name, namespace string, change func(old *unstructured.Unstructured) (*unstructured.Unstructured, error)) error {
	target := []client.OpOption{
		client.WithName(name, namespace),
		client.WithGR(gr),
	}

	// The revision of an object that does not exist is 0.
	stored := &client.KeyValue{}
	_, err := s.client.Get(ctx, s.prefix, append(slices.Clone(target),
		client.WithResponse(func(kv *client.KeyValue) error {
			stored = kv
			return nil
		}),
	)...)
	if err != nil {
		return err
	}

	var mediaType string
	var old *unstructured.Unstructured
	if stored.Key == nil {
		mediaType, err = client.MediaTypeFromGR(gr)
		if err != nil {
			return err
		}
	} else {
		mediaType, err = encoding.DetectMediaType(stored.Value)
		if err != nil {
			return err
		}
		_, data, err := encoding.Convert(scheme.Codecs, mediaType, encoding.JSONMediaType, stored.Value)
		if err != nil {
			return err
		}
		old = &unstructured.Unstructured{}
		if err := old.UnmarshalJSON(data); err != nil {
			return err
		}
	}

	obj, err := change(old.DeepCopy())
	if err != nil {
		return err
	}
	if obj.GetName() != name || obj.GetNamespace() != namespace {
		return fmt.Errorf("the name and namespace can not be changed")
	}
	if old != nil && equality.Semantic.DeepEqual(obj.Object, old.Object) {
		return s.printer.Print(stored)
	}

	data, err := encodeForStorage(obj, mediaType)
	if err != nil {
		return err
	}
	if s.dryRun {
		return s.printer.Print(&client.KeyValue{Key: stored.Key, Value: data})
	}
	err = s.client.Put(ctx, s.prefix, data, append(slices.Clone(target),
		client.WithModRevision(stored.ModRevision),
		client.WithResponse(s.printer.Print),
	)...)
	return err
}

// encodeForStorage returns the object as it is stored in etcd.
func encodeForStorage(obj *unstructured.Unstructured, mediaType string) ([]byte, error) {
	obj.SetResourceVersion("")
	obj.SetSelfLink("")

	data, err := obj.MarshalJSON()
	if err != nil {
		return nil, err
	}
	_, data, err = encoding.Convert(scheme.Codecs, encoding.JSONMediaType, mediaType, data)
	return data, err
}

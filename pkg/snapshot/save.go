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
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/kwok-ci/kectl/pkg/client"
	"github.com/kwok-ci/kectl/pkg/encoding"
	"github.com/kwok-ci/kectl/pkg/scheme"
	"github.com/kwok-ci/kectl/pkg/snapshot/handle"
	"github.com/kwok-ci/kectl/pkg/utils/yaml"
	"github.com/kwok-ci/kectl/pkg/wellknown"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/utils/clock"
)

// SaveConfig is the combination of the impersonation config
// and the PagerConfig.
type SaveConfig struct {
	Client client.Client
	Scheme *runtime.Scheme
	Codecs serializer.CodecFactory
	Prefix string
}

// Saver is a snapshot saver.
type Saver struct {
	SaveConfig

	rev int64
	// track holds the last recorded state of each object, by kind as different kinds can share a name.
	track    map[schema.GroupVersionKind]map[handle.ObjectRef]json.RawMessage
	baseTime time.Time
	clock    clock.PassiveClock
}

// NewSaver creates a new snapshot saver.
func NewSaver(saveConfig SaveConfig) (*Saver, error) {

	return &Saver{
		SaveConfig: saveConfig,
		track:      map[schema.GroupVersionKind]map[handle.ObjectRef]json.RawMessage{},
		clock:      clock.RealClock{},
	}, nil
}

// trackOf returns the tracked objects of the kind.
func (s *Saver) trackOf(gvk schema.GroupVersionKind) map[handle.ObjectRef]json.RawMessage {
	if s.track[gvk] == nil {
		s.track[gvk] = map[handle.ObjectRef]json.RawMessage{}
	}
	return s.track[gvk]
}

// decode returns the object of kv and its JSON. It is the last known one if kv is deleted.
func (s *Saver) decode(kv *client.KeyValue) (*unstructured.Unstructured, []byte, error) {
	value := kv.Value
	if value == nil {
		value = kv.PrevValue
	}

	inMediaType, err := encoding.DetectMediaType(value)
	if err != nil {
		return nil, nil, err
	}
	_, data, err := encoding.Convert(s.Codecs, inMediaType, encoding.JSONMediaType, value)
	if err != nil {
		return nil, nil, err
	}

	obj := &unstructured.Unstructured{}
	err = obj.UnmarshalJSON(data)
	if err != nil {
		return nil, nil, err
	}
	return obj, data, nil
}

// warnSkipped tells that an object or change is missing in the recording, for example because its value is encrypted.
func warnSkipped(what string, kv *client.KeyValue, err error) {
	slog.Warn("the recording is incomplete, skip "+what+" that can not be decoded",
		"err", err,
		"key", string(kv.Key),
	)
}

func (s *Saver) save(encoder *yaml.Encoder, kv *client.KeyValue) error {
	obj, data, err := s.decode(kv)
	if err != nil {
		warnSkipped("an object", kv, err)
		return nil
	}

	if obj.GetName() == "" {
		return nil
	}

	err = encoder.Encode(obj)
	if err != nil {
		return err
	}

	s.trackOf(obj.GroupVersionKind())[handle.KObj(obj)] = data
	return nil
}

// Save saves the snapshot of cluster
func (s *Saver) Save(ctx context.Context, encoder *yaml.Encoder) error {
	rev, err := s.Client.Get(ctx, s.Prefix,
		client.WithResponse(func(kv *client.KeyValue) error {
			return s.save(encoder, kv)
		}),
	)
	if err != nil {
		return err
	}

	s.rev = rev
	return nil
}

// gvrFromKey returns the resource of the kind stored in the key.
func gvrFromKey(prefix string, key []byte, gvk schema.GroupVersionKind) schema.GroupVersionResource {
	if scheme.IsCustomGroup(gvk.Group) {
		// The plural of a custom resource is up to its definition, but it is always part of the key.
		rest, ok := strings.CutPrefix(string(key), strings.TrimSuffix(prefix, "/")+"/"+gvk.Group+"/")
		if resource, _, found := strings.Cut(rest, "/"); ok && found {
			return gvk.GroupVersion().WithResource(resource)
		}
	}
	return gvrFromGVK(gvk)
}

// gvrFromGVK returns the resource the kind is stored under.
func gvrFromGVK(gvk schema.GroupVersionKind) schema.GroupVersionResource {
	gr, _, ok := wellknown.CorrectGroupResource(schema.GroupResource{
		Group:    gvk.Group,
		Resource: gvk.Kind,
	})
	if ok {
		return gvk.GroupVersion().WithResource(gr.Resource)
	}

	gvr, _ := meta.UnsafeGuessKindToResource(gvk)
	return gvr
}

func (s *Saver) buildResourcePatch(kv *client.KeyValue) (*handle.ResourcePatch, error) {
	obj, _, err := s.decode(kv)
	if err != nil {
		what := "a change"
		if kv.Value == nil {
			what = "a deletion"
		}
		warnSkipped(what, kv, err)
		return nil, nil
	}

	if obj.GetName() == "" {
		return nil, nil
	}

	gvk := obj.GroupVersionKind()

	gvr := gvrFromKey(s.Prefix, kv.Key, gvk)

	rp := handle.ResourcePatch{}
	rp.TypeMeta = handle.ResourcePatchType
	rp.SetTargetGroupVersionResource(gvr)
	rp.SetTargetName(obj.GetName(), obj.GetNamespace())

	// base time is the time of the first object
	if s.baseTime.IsZero() {
		now := s.clock.Now()
		s.baseTime = now
	} else {
		now := s.clock.Now()
		rp.SetDuration(now.Sub(s.baseTime))
	}

	switch {
	case kv.Value != nil:
		// Get patch meta directly from scheme
		patchMeta, err := PatchMetaFromStruct(gvk)
		if err != nil {
			return nil, err
		}

		err = rp.SetContent(obj, s.trackOf(gvk), patchMeta)
		if err != nil {
			return nil, err
		}
	default:
		rp.SetDelete(obj, s.trackOf(gvk))
	}

	return &rp, nil
}

// Record records the snapshot of cluster.
func (s *Saver) Record(ctx context.Context, encoder *yaml.Encoder) error {
	return s.Client.Watch(ctx, s.Prefix,
		client.WithRevision(s.rev),
		client.WithResponse(func(kv *client.KeyValue) error {
			rp, err := s.buildResourcePatch(kv)
			if err != nil {
				return err
			}
			if rp == nil {
				return nil
			}

			return encoder.Encode(rp)
		}),
	)
}

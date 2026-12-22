/*
Copyright 2025 The Kubernetes Authors.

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
	"fmt"
	"io"

	"github.com/kwok-ci/kectl/pkg/client"
)

type Printer interface {
	Print(kv *client.KeyValue) error
}

// objectValue returns the value to print for kv.
// A deleted key has no value, so its last known value is used instead.
func objectValue(kv *client.KeyValue) []byte {
	if kv.Value == nil {
		return kv.PrevValue
	}
	return kv.Value
}

func NewPrinter(w io.Writer, printerType string) (Printer, error) {
	switch printerType {
	case "key":
		return &keyPrinter{w: w}, nil
	case "yaml":
		return &yamlPrinter{w: w}, nil
	case "json":
		return &jsonPrinter{w: w}, nil
	case "none":
		return &nonePrinter{}, nil
	}
	return nil, fmt.Errorf("unsupported printer %s", printerType)
}

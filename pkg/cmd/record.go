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

package cmd

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/kwok-ci/kectl/pkg/client"
	"github.com/kwok-ci/kectl/pkg/scheme"
	"github.com/kwok-ci/kectl/pkg/snapshot"
	"github.com/kwok-ci/kectl/pkg/snapshot/handle"
	"github.com/kwok-ci/kectl/pkg/utils/compress"
	"github.com/kwok-ci/kectl/pkg/utils/yaml"
	"github.com/spf13/cobra"
)

type recordFlagpole struct {
	Prefix   string
	Path     string
	Snapshot bool
}

func newCtlRecordCommand() *cobra.Command {
	flags := &recordFlagpole{}

	cmd := &cobra.Command{
		Args:  cobra.NoArgs,
		Use:   "record",
		Short: "Record the recording from the cluster",
		RunE: func(cmd *cobra.Command, args []string) error {
			etcdclient, err := clientFromCmd(cmd)
			if err != nil {
				return err
			}
			err = recordCommand(cmd.Context(), etcdclient, flags)
			if err != nil {
				return err
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&flags.Prefix, "prefix", "/registry", "prefix to prepend to the resource")
	cmd.Flags().StringVar(&flags.Path, "path", "", "Path to the recording")
	cmd.Flags().BoolVar(&flags.Snapshot, "snapshot", false, "Only save the snapshot")
	return cmd
}

func recordCommand(ctx context.Context, etcdclient client.Client, flags *recordFlagpole) (err error) {
	saver, err := snapshot.NewSaver(snapshot.SaveConfig{
		Client: etcdclient,
		Prefix: flags.Prefix,
		Codecs: scheme.Codecs,
		Scheme: scheme.Scheme,
	})
	if err != nil {
		return err
	}

	// An existing recording is only overwritten once there is something to record.
	f, err := openOverwriteFile(flags.Path)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, f.Close())
	}()

	wc := compress.Compress(flags.Path, f)
	defer func() {
		// Closing writes the end of the compressed data, even if there is none.
		if err != nil && !f.overwritten {
			return
		}
		err = errors.Join(err, wc.Close())
		if err == nil {
			err = f.overwrite()
		}
	}()

	// Stop on a signal instead of being killed by it, so that the
	// compressed recording is flushed and closed properly.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	var writer io.Writer = wc

	startTime := time.Now()
	writer = handle.NewWriteHook(writer, func(bytes []byte) []byte {
		return handle.ReplaceTimeToRelative(startTime, bytes)
	})

	encoder := yaml.NewEncoder(writer)

	err = saver.Save(ctx, encoder)
	if err != nil {
		return err
	}

	if flags.Snapshot {
		return nil
	}

	slog.Info("Press Ctrl+C to stop recording resources")

	err = saver.Record(ctx, encoder)
	if err != nil {
		return err
	}

	return nil
}

// overwriteFile keeps the previous content of the file until the first write.
type overwriteFile struct {
	*os.File
	overwritten bool
}

func openOverwriteFile(path string) (*overwriteFile, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0666)
	if err != nil {
		return nil, err
	}
	return &overwriteFile{File: f}, nil
}

// Write overwrites the file.
func (f *overwriteFile) Write(p []byte) (int, error) {
	if err := f.overwrite(); err != nil {
		return 0, err
	}
	return f.File.Write(p)
}

// overwrite drops the previous content, unless that is already done.
func (f *overwriteFile) overwrite() error {
	if f.overwritten {
		return nil
	}
	info, err := f.Stat()
	if err != nil {
		return err
	}
	// Pipes and devices have no content to drop.
	if info.Mode().IsRegular() {
		if err := f.Truncate(0); err != nil {
			return err
		}
	}
	f.overwritten = true
	return nil
}

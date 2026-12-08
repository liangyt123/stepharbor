package preset

import (
	"context"
	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/plugins/codec/record"
	appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"
	"testing"
	"time"
)

func TestPresetOptions(t *testing.T) {
	custom := record.RecordOptions{Encoding: record.JSON, Compression: record.None}
	cfg := Memory(WithWorkers(12), WithCodec(custom), func(c *stepharbor.Config) {
		c.ShutdownTimeout = time.Second
	})
	if cfg.Workers != 12 || cfg.RecordCodec != custom || cfg.ShutdownTimeout != time.Second {
		t.Fatal("configuration override lost")
	}
	if Memory().RecordCodec == nil {
		t.Fatal("missing default codec")
	}
	if New(appstorage.Memory(), WithCodec(custom)).RecordCodec != custom {
		t.Fatal("explicit codec replaced")
	}
}

func TestMemoryPreset(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	app, err := stepharbor.Open(ctx, Memory())
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	h, err := stepharbor.BindTask(app, "preset", "1", func(_ context.Context, n int) (int, error) { return n * 2, nil })
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Start(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := h.Run(ctx, "job", 21)
	if err != nil || got != 42 {
		t.Fatalf("got %d, error %v", got, err)
	}
}

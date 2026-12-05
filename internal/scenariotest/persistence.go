package scenariotest

import(
	"sync/atomic"
	"testing"

	"stepharbor/src/worker"
)

type batchCounters struct {
	calls,items,capacity,peak,singletons,nanos atomic.Int64
}

// TrackPersistence records the actual adapter dispatches (not physical SQL
// statements). Cleanup runs after scenario workers have been joined.
func TrackPersistence(t *testing.T,scenario,backend string)func(worker.PersistenceBatch){
	t.Helper()
	var apply,advance batchCounters
	t.Cleanup(func(){
		for _,entry:=range []struct{name string;c *batchCounters}{{"apply",&apply},{"advance",&advance}}{
			c:=entry.c
			calls,items,capacity:=c.calls.Load(),c.items.Load(),c.capacity.Load()
			if calls==0||capacity==0{continue}
			t.Logf("PERSISTENCE_REPORT scenario=%s backend=%s op=%s calls=%d items=%d mean_batch=%.2f fill_pct=%.2f singleton_pct=%.2f peak=%d mean_ms=%.3f",
				scenario,backend,entry.name,calls,items,float64(items)/float64(calls),
				float64(items)*100/float64(capacity),float64(c.singletons.Load())*100/float64(calls),
				c.peak.Load(),float64(c.nanos.Load())/float64(calls)/1e6)
		}
	})
	return func(batch worker.PersistenceBatch){
		c:=&apply;if batch.Advance{c=&advance}
		size:=int64(batch.Size)
		c.calls.Add(1);c.items.Add(size);c.capacity.Add(int64(batch.Capacity));c.nanos.Add(batch.Duration.Nanoseconds())
		if size==1{c.singletons.Add(1)}
		for old:=c.peak.Load();size>old;old=c.peak.Load(){if c.peak.CompareAndSwap(old,size){break}}
	}
}

# Native runtime capacity evidence

Capacity claims require reproducible measurements on disposable infrastructure. Benchmarks cover the pure runtime index, reconcile burst tracking, and event fan-out:

```sh
go test ./internal/native ./internal/nativemigration ./internal/uilive/services \
  -run '^$' -bench 'RuntimeIndex|ReconcileBurst|EventFanout' -benchmem -count=5
```

The opt-in capacity harness requires `LUNCUR_LOAD_E2E=1`, a disposable context, and lab namespace labels. Do not infer production capacity from unit benchmarks, filled queues, or skipped cells. Publish only measured cells with SHA, topology, limits, raw timings, errors and recovery time.

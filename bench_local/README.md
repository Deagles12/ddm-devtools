# RTX 3060 local retrieval benchmark (protocol 1)

Compare **the same workload** across local inference models/profiles. It is a small exact lookup and evidence-grading test, not a measure of general coding ability or tool-choice quality. The harness chooses one fixed MCP operation, not the model. No external packages, downloads, API keys, model-directed shell or paid services. Use only a local backend with **no upstream fallback**. Loopback alone does not prove inference is local.

Build DDM from the checkout you want to measure. Example PowerShell:
```powershell
go build -o bench-ddm.exe .
$env:DDM_BENCH_EXE = (Resolve-Path bench-ddm.exe).Path
python -B -m unittest discover -s bench_local -v
```

Start your installed inference server in offline mode, bound to 127.0.0.1; warm-up/readiness is not timed as model load. Record server start-to-ready separately if comparing cold startup. Use the same GPU, driver, settings, CPU/RAM, power plan, background apps, seeds, effective context/offload, cache policy, tokenizer and concurrency for comparisons. Archive launch profile privately. Pass each GGUF shard via a separate --weights flag; include derived weights or sidecars used by custom runtimes too. Do not reuse output filenames. Example:
```powershell
python bench_local/benchmark.py --local-only-confirmed --port 8214 --model MODEL_ID --repeat 5 --timeout 120 --ddm ./bench-ddm.exe --runtime C:/models/engine.exe --settings C:/models/active-profile.json --weights C:/models/model.gguf --out ./run-A-1.jsonl
```
Requires nvidia-smi and a verified RTX 3060 with 12,288 MiB; on multi-GPU hosts explicitly select the 3060 **in the runtime**. Python only checks inventory. Settings and weights are hashed, not uploaded. A fixed MCP fixture has two hits and two near/exact misses. Every attempt starts a fresh uncached DDM process. Validate success against both local evidence and the strict JSON answer. No fuzzy grading, retries or unit-test outputs mixed with inference. The grammar/schema is not forced so failures remain visible. Expect identical fixture inputs, not bitwise-deterministic inference.

JSONL contains a manifest, the first model request, each repeated task, and summary. Warm summary excludes first request, weight checksums, binary builds, hardware enumeration, server startup and model loading; it **includes** the serial MCP and HTTP work and failures. Record newly started vs already-resident vs previously warmed separately. For comparisons use >=5 repeats per run and alternate models A/B and B/A; inspect per-case misses and number of samples before interpreting p95. Fixed order makes warm-cache behavior comparable but is not independent sampling.

* Successful tasks/hour = verified passes × 3600 / measured warm wall seconds.
* Tokens/success = all reported tokens, including failures, / passes; null if no successes or any HTTP attempt has unknown usage. If no model request was attempted, token use for that attempt is zero.
* API USD/success = 0 only for certified local inference with a success; electricity, depreciation and labor are not measured. Not a total-cost estimate.
* Tool-call success rate = non-error, schema-valid DDM lookup responses / attempted lookups. A valid zero-match response is a tool success, not by itself a task success. Latency is end-to-end, not decode tokens/s.

## Repository audit at b6c356a
* **Hooks:** no tracked Git hook directory or hook installer found in the file inventory, no core.hooksPath in the isolated checkout. This does not audit all user/global hooks. Keep approvals outside model output.
* **Skill:** root SKILL.md already advises exact queries, batching independent tasks, budgeted get_context, index refresh after edits and distinguishing source checks from gameplay. Measure exact-lookup workloads before broadening context; index bytes are not model tokens.
* **MCP:** Go and Rust implementations with parity coverage; Go is normal portable release. Do not introduce another agent loop or a new MCP method just for benchmark telemetry. Record the precise binary hash. Existing native performance benchmarks measure index/search; keep those results separate from model-assisted task scores.
* **Actions:** push/PR Linux+Windows matrix with read-only contents, Go tests/vet/race, Windows portable install test, locked Rust build/tests and Go↔Rust MCP parity. This change reuses the runner's built DDM executable in the offline unit/native tests. No GPU, provider calls, third-party installs or credentials in the benchmark CI step. Existing checkout/setup-go actions use major tags, not immutable SHAs; review dependency pinning separately.

## Observed baseline
See [the recorded JSONL](rtx3060-qwen4-8k.jsonl). RTX 3060 12 GiB, Strata engine 0.1.77 CUDA13, Qwen4-35B-A3B IQ2_S, MTP, 8192 context, one request at a time. First request after server readiness: 0.844 s (model loading excluded). Warm: 20/20 passes, 8.359 s total, 8613.47 successful fixture tasks/hour, 78 tokens/success, zero marginal API USD, 20/20 tool calls, end-to-end p50 0.406 s / p95 0.485 s. Four tiny repeated tasks; not a before/after improvement or production coding throughput. Driver, SHA-256 values and individual timings are in the manifest. A second model, energy cost, model loading time and multi-turn tool selection were not measured.

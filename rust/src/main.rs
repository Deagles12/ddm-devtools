//! Experimental stdio host. A single Go companion owns legacy state.
use ddm_core::Index;
use serde::Deserialize;
use serde_json::{json, Value};
use std::{
    collections::HashMap,
    env,
    io::{self, BufRead, BufReader, Read, Write},
    path::PathBuf,
    process::{Command, ExitCode, Stdio},
    sync::{
        atomic::{AtomicBool, AtomicU64, Ordering},
        Arc, Mutex,
    },
    thread,
    time::{Duration, Instant},
};
use tokio::{sync::Semaphore, task::JoinSet};

fn native_roots(args: &[String]) -> Option<Vec<PathBuf>> {
    if args.first()?.as_str() != "mcp" {
        return None;
    }
    let mut args = args[1..].iter();
    let mut roots = vec![];
    let mut no_cache = false;
    while let Some(arg) = args.next() {
        match arg.as_str() {
            "--no-cache" | "-no-cache" => no_cache = true,
            "--root" | "-root" => {
                let path = dunce::canonicalize(args.next()?).ok()?;
                if !roots.contains(&path) {
                    roots.push(path)
                }
            }
            _ => return None,
        }
    }
    (no_cache && !roots.is_empty() && roots.iter().all(|r| r.is_dir())).then_some(roots)
}

#[derive(Deserialize, Default)]
#[serde(default, deny_unknown_fields)]
struct Arguments {
    query: String,
    class: String,
    exact: bool,
    limit: i64,
    force: bool,
    path: String,
    from: i64,
    to: i64,
    argc: Option<i64>,
    argument_types: Option<Vec<String>>,
    budget_bytes: i64,
    kind: String,
    offset: i64,
    jobs: Vec<Value>,
}

#[derive(Clone, Copy)]
enum Tool {
    Class,
    Method,
    Describe,
    Inheritance,
    Check,
    Stats,
    Refresh,
    Refs,
    Dependencies,
    Call,
    Symbols,
    Context,
    Read,
    Map,
    Batch,
}
fn native_request(params: &Value) -> Option<(Arguments, Tool)> {
    let method = match params.get("name")?.as_str()? {
        "batch" => Tool::Batch,
        "dependencies" => Tool::Dependencies,
        "check_call" => Tool::Call,
        "read_source" => Tool::Read,
        "project_map" => Tool::Map,
        "get_context" => Tool::Context,
        "search_symbols" => Tool::Symbols,
        "index_stats" => Tool::Stats,
        "refresh_index" => Tool::Refresh,
        "find_references" => Tool::Refs,
        "find_class" => Tool::Class,
        "find_method" => Tool::Method,
        "describe_class" => Tool::Describe,
        "inheritance" => Tool::Inheritance,
        "check_method" => Tool::Check,
        _ => return None,
    };
    let args: Arguments =
        serde_json::from_value(params.get("arguments").cloned().unwrap_or(json!({}))).ok()?;
    if matches!(method, Tool::Batch)
        && args.jobs.len() <= 16
        && args.jobs.iter().any(|job| {
            matches!(
                job["name"].as_str(),
                None | Some("batch" | "refresh_index" | "index_stats")
            ) || native_request(job).is_none()
        })
    {
        return None;
    }
    if matches!(method, Tool::Context | Tool::Map | Tool::Read) {
        return Some((args, method));
    }
    if matches!(method, Tool::Symbols) && (!args.class.is_empty() || !args.path.is_empty()) {
        return None;
    }
    ((args.path.is_empty() || args.path == ".") && args.query.is_ascii() && args.class.is_ascii())
        .then_some((args, method))
}

#[derive(Default)]
struct Snapshot {
    index: Arc<Index>,
    at: Option<Instant>,
    timestamp: String,
    hits: usize,
    parsed: usize,
    scans: usize,
    refreshing: bool,
}

impl Snapshot {
    fn stats(&self, roots: &[PathBuf], lookups: u64, elapsed: Option<Duration>) -> Value {
        let c = self.index.counts();
        json!({
            "roots":roots,"files":c.files,"classes":c.classes,"methods":c.methods,
            "cache_hits":self.hits,"files_parsed":self.parsed,"lookups":lookups,"skipped":c.skipped,
            "problems":(!c.problems.is_empty()).then_some(&c.problems),
            "scanned":elapsed.is_some(),"elapsed_ms":elapsed.unwrap_or_default().as_micros() as f64/1000.,
            "last_refresh":if self.timestamp.is_empty(){"0001-01-01T00:00:00Z"}else{&self.timestamp},
            "refresh_in_progress":self.refreshing,
            "cache_policy":"RAM + optional disk snapshot; watched daemon reconciles every 30s, otherwise 5s metadata refresh",
            "watch_healthy":false,"path_refreshes":0,"full_refreshes":self.scans,
            "reference_candidates":c.refs,"reference_truncated_files":c.truncated,"disk_entries_loaded":0,"cache_error":""
        })
    }
    fn fresh(&self) -> bool {
        self.at
            .is_some_and(|at| self.refreshing || at.elapsed() < Duration::from_secs(5))
    }
}

struct Session {
    roots: Vec<PathBuf>,
    lookups: AtomicU64,
    initialized: AtomicBool,
    snapshot: Mutex<Snapshot>,
    writer: Mutex<()>,
}

impl Session {
    fn lookup(&self, args: Arguments, tool: Tool) -> Result<Value, String> {
        if matches!(tool, Tool::Batch) {
            if !(1..=16).contains(&args.jobs.len()) {
                return Err("batch requires 1–16 jobs".into());
            }
            let mut results = vec![];
            for job in args.jobs {
                let (a, t) = native_request(&job).ok_or("invalid batch job")?;
                results.push(match self.lookup(a, t) {
                    Ok(result) => json!({"name":job["name"],"result":result}),
                    Err(error) => json!({"name":job["name"],"error":error}),
                });
            }
            return Ok(json!({"results":results}));
        }
        if matches!(tool, Tool::Dependencies) && args.class.trim().is_empty() {
            return Err("class required".into());
        }

        match tool {
            Tool::Class | Tool::Method if args.query.trim().is_empty() => {
                return Err("query required".into())
            }
            Tool::Describe | Tool::Inheritance if args.class.is_empty() => {
                return Err("class required".into())
            }
            Tool::Check if args.query.is_empty() || args.class.is_empty() => {
                return Err("class and query required".into())
            }
            _ => {}
        }
        if matches!(tool, Tool::Refs) && !ddm_core::references::valid_ident(&args.query) {
            return Err("query must be a method identifier".into());
        }
        if matches!(tool, Tool::Read) {
            return ddm_core::source::read_source(&self.roots, &args.path, args.from, args.to);
        }
        let scope = if matches!(tool, Tool::Map) && !args.path.is_empty() {
            Some(ddm_core::source::resolve(&self.roots, &args.path)?)
        } else {
            None
        };
        let context = if matches!(tool, Tool::Context) {
            Some(ddm_core::ContextQuery::new(
                &args.query,
                args.limit,
                args.budget_bytes,
                &args.path,
                &self.roots,
            )?)
        } else {
            None
        };
        let started = Instant::now();
        let explicit = matches!(tool, Tool::Refresh);
        if matches!(tool, Tool::Stats) {
            return Ok(self.snapshot.lock().unwrap().stats(
                &self.roots,
                self.lookups.load(Ordering::Relaxed),
                None,
            ));
        }
        if explicit || !self.snapshot.lock().unwrap().fresh() {
            let _guard = self.writer.lock().unwrap();
            let mut state = self.snapshot.lock().unwrap();
            if explicit || !state.fresh() {
                state.refreshing = true;
                let previous = state.index.clone();
                drop(state);
                let next = Index::refresh(
                    &self.roots,
                    (!(explicit && args.force)).then_some(&previous),
                );
                state = self.snapshot.lock().unwrap();
                state.refreshing = false;
                let next = next.map_err(|e| e.to_string())?;
                state.hits += next.counts().hits;
                state.parsed += next.counts().parsed;
                state.scans += 1;
                state.at = Some(Instant::now());
                state.timestamp = time::OffsetDateTime::now_utc()
                    .replace_nanosecond(0)
                    .unwrap()
                    .format(&time::format_description::well_known::Rfc3339)
                    .unwrap();
                state.index = Arc::new(next);
                self.initialized.store(true, Ordering::Release);
                if explicit {
                    return Ok(state.stats(
                        &self.roots,
                        self.lookups.load(Ordering::Relaxed),
                        Some(started.elapsed()),
                    ));
                }
            }
        }
        let index = self.snapshot.lock().unwrap().index.clone();
        let result = match tool {
            Tool::Stats | Tool::Refresh | Tool::Batch | Tool::Read => unreachable!(),
            Tool::Map => Ok(index.project_map(&self.roots, scope.as_deref(), args.limit)),
            Tool::Context => index.get_context(context.as_ref().unwrap()),
            Tool::Dependencies => index.dependencies(&args.class, args.limit),
            Tool::Call => {
                let response = index.check_call(
                    &args.class,
                    &args.query,
                    args.argc,
                    args.argument_types,
                    args.limit,
                )?;
                self.lookups.fetch_add(1, Ordering::Relaxed);
                return Ok(response);
            }
            Tool::Symbols => {
                let response = index.search_symbols(
                    &args.query,
                    &args.kind,
                    args.limit,
                    args.offset,
                    args.budget_bytes,
                )?;
                self.lookups.fetch_add(1, Ordering::Relaxed);
                return Ok(response);
            }
            Tool::Refs => index.find_references(&args.query, args.limit),
            Tool::Class | Tool::Method => index.find(
                &args.query,
                matches!(tool, Tool::Method),
                &args.class,
                args.exact,
                args.limit,
            ),
            Tool::Describe => index.describe(&args.class, args.limit),
            Tool::Inheritance => index.inheritance(&args.class, args.limit),
            Tool::Check => index.check_method(&args.class, &args.query),
        }?;
        if !matches!(tool, Tool::Check | Tool::Dependencies) {
            self.lookups.fetch_add(1, Ordering::Relaxed);
        }
        Ok(result)
    }
}
fn compact(result: Value) -> Result<String, String> {
    let text = result
        .to_string()
        .replace('\u{2028}', "\\u2028")
        .replace('\u{2029}', "\\u2029");
    if text.len() > 32000 {
        return Err(format!(
            "result exceeds 32000 bytes ({}); retry with smaller limits or fewer batch jobs",
            text.len()
        ));
    }
    Ok(text)
}

fn send(response: Value) -> io::Result<()> {
    writeln!(io::stdout().lock(), "{response}")
}

fn key(id: &Value) -> Option<String> {
    (id.is_number() || id.is_string()).then(|| id.to_string())
}

type Pending = Arc<Mutex<HashMap<String, Arc<AtomicBool>>>>;

#[tokio::main(worker_threads = 2)]
async fn main() -> io::Result<ExitCode> {
    let args: Vec<_> = env::args_os().skip(1).collect();
    let mut backend = Command::new(
        env::current_exe()?.with_file_name(format!("ddm-go{}", env::consts::EXE_SUFFIX)),
    );
    backend.args(&args);
    let strings: Option<Vec<_>> = args.into_iter().map(|s| s.into_string().ok()).collect();
    let Some(roots) = strings.as_deref().and_then(native_roots) else {
        return Ok(exit_code(backend.status()?));
    };
    let mut child = backend
        .env("DDM_RUST_BRIDGE", "1")
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .spawn()?;
    let mut pipe = child.stdin.take().unwrap();
    let output = child.stdout.take().unwrap();
    let relay = thread::spawn(move || -> io::Result<()> {
        let mut out = BufReader::new(output);
        let mut line = vec![];
        loop {
            line.clear();
            if out.read_until(b'\n', &mut line)? == 0 {
                return Ok(());
            }
            io::stdout().lock().write_all(&line)?;
        }
    });
    let mut native = Some(Arc::new(Session {
        roots,
        lookups: AtomicU64::new(0),
        initialized: AtomicBool::new(false),
        snapshot: Mutex::default(),
        writer: Mutex::new(()),
    }));
    let pending: Pending = Default::default();
    let slots = Arc::new(Semaphore::new(4));
    let mut tasks = JoinSet::new();
    let mut input = io::stdin().lock();
    let mut buf = vec![];
    loop {
        while let Some(done) = tasks.try_join_next() {
            done.map_err(io::Error::other)??
        }
        buf.clear();
        if input.by_ref().take(4 << 20).read_until(b'\n', &mut buf)? == 0 {
            break;
        }
        if buf.len() == 4 << 20 && !buf.ends_with(b"\n") {
            break;
        }
        // Once Rust jobs have drained, preserve all subsequent JSON-RPC frames
        // byte-for-byte, including opaque request IDs.
        if native.is_none() && pending.lock().unwrap().is_empty() {
            pipe.write_all(&buf)?;
            continue;
        }
        let Ok(req) = serde_json::from_slice::<Value>(&buf) else {
            send(
                json!({"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"Parse error"}}),
            )?;
            continue;
        };
        if req["method"] == "ddm/internal/handoff" && req.get("id").is_none() {
            continue;
        }
        let method = req["method"].as_str().unwrap_or("");
        let Some(id) = req.get("id") else {
            if method == "notifications/cancelled" {
                if let Some(k) = key(&req["params"]["requestId"]) {
                    if let Some(cancel) = pending.lock().unwrap().get(&k) {
                        cancel.store(true, Ordering::Release);
                        continue;
                    }
                }
            }
            pipe.write_all(&buf)?;
            continue;
        };
        if method == "ping" {
            send(json!({"jsonrpc":"2.0","id":id,"result":{}}))?;
            continue;
        }
        if method != "tools/call" {
            pipe.write_all(&buf)?;
            continue;
        }
        let k = key(id);
        let error = {
            let active = pending.lock().unwrap();
            match &k {
                None => Some("invalid request id"),
                Some(k) if active.contains_key(k) => Some("request id already active"),
                _ if active.len() >= 64 => Some("server busy: pending request limit reached"),
                _ => None,
            }
        };
        if let Some(message) = error {
            send(json!({"jsonrpc":"2.0","id":id,"error":{"code":-32000,"message":message}}))?;
            continue;
        }
        let (Some(session), Some((args, tool))) = (&native, native_request(&req["params"])) else {
            // Once full analysis is needed, every subsequent query sees the same
            // Go generation, including explicit refreshes and nested batch jobs.
            if let Some(old) = native.take() {
                let warm = old.initialized.load(Ordering::Acquire)
                    && req["params"]["name"] != "refresh_index";
                let lookups = old.lookups.load(Ordering::Relaxed);
                drop(old);
                writeln!(
                    pipe,
                    "{}",
                    json!({"jsonrpc":"2.0","method":"ddm/internal/handoff","params":{"lookups":lookups,"warm":warm}})
                )?;
            }
            pipe.write_all(&buf)?;
            continue;
        };
        let session = session.clone();
        let k = k.unwrap();
        let id = id.clone();
        let cancel = Arc::new(AtomicBool::new(false));
        pending.lock().unwrap().insert(k.clone(), cancel.clone());
        let active = pending.clone();
        let slots = slots.clone();
        tasks.spawn(async move {
            let _permit = slots.acquire_owned().await.unwrap();
            if cancel.load(Ordering::Acquire) {
                active.lock().unwrap().remove(&k);
                return Ok(());
            }
            let result = tokio::task::spawn_blocking(move || {
                session.lookup(args, tool).and_then(compact)
            }).await.map_err(io::Error::other)?;
            active.lock().unwrap().remove(&k);
            if !cancel.load(Ordering::Acquire) {
                let failed = result.is_err();
                let text = result.unwrap_or_else(|s| s);
                send(json!({"jsonrpc":"2.0","id":id,"result":{"isError":failed,"content":[{"type":"text","text":text}]}}))?;
            }
            Ok::<_,io::Error>(())
        });
    }
    drop(pipe);
    while let Some(done) = tasks.join_next().await {
        done.map_err(io::Error::other)??
    }
    relay.join().unwrap()?;
    Ok(exit_code(child.wait()?))
}

fn exit_code(status: std::process::ExitStatus) -> ExitCode {
    ExitCode::from(status.code().unwrap_or(1) as u8)
}

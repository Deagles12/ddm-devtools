//! Native MCP session. The legacy CLI and persistent daemon remain separate entry points.
use ddm_core::Index;
use serde::Deserialize;
use serde_json::{json, Value};
use std::{
    collections::HashMap,
    env,
    io::{self, BufRead, Read, Write},
    path::PathBuf,
    process::{Command, ExitCode},
    sync::{
        atomic::{AtomicBool, AtomicU64, Ordering},
        Arc, Mutex,
    },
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
            "--no-cache" | "-no-cache" | "--no-cache=true" | "-no-cache=true" => no_cache = true,
            "--no-cache=false" | "-no-cache=false" => no_cache = false,
            "--auto-vanilla=false" | "-auto-vanilla=false" => {}
            s if matches!(s, "--root" | "-root")
                || s.starts_with("--root=")
                || s.starts_with("-root=") =>
            {
                let root = match s.split_once('=') {
                    Some((_, v)) => v,
                    None => args.next()?,
                };
                let path = dunce::canonicalize(root).ok()?;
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
#[serde(default)]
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
    prefix: String,
    workshop_id: String,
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
    Validate,
    Changed,
    Review,
    Impact,
    Callsite,
    Audit,
    Assets,
    Release,
    Logs,
    Diagnose,
}
fn native_request(params: &Value) -> Result<(Arguments, Tool), String> {
    let name = params["name"].as_str().unwrap_or_default();
    let method = match name {
        "validate_enforce" => Tool::Validate,
        "validate_changed" => Tool::Changed,
        "review_diff" => Tool::Review,
        "impact_analysis" => Tool::Impact,
        "resolve_callsite" => Tool::Callsite,
        "audit_mod" => Tool::Audit,
        "asset_audit" => Tool::Assets,
        "release_check" => Tool::Release,
        "analyze_logs" => Tool::Logs,
        "diagnose_log" => Tool::Diagnose,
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
        _ => return Err(format!("unknown tool {name:?}")),
    };
    let mut arguments = params["arguments"].clone();
    if arguments.is_null() {
        arguments = json!({})
    }
    if let Some(map) = arguments.as_object_mut() {
        map.retain(|_, v| !v.is_null());
    }
    let args = serde_json::from_value(arguments).map_err(|e| e.to_string())?;
    Ok((args, method))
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
                if matches!(job["name"].as_str(), Some("refresh_index" | "batch")) {
                    results.push(json!({"error":"nested batch and refresh not allowed"}));
                    continue;
                }
                results.push(
                    match native_request(&job).and_then(|(a, t)| self.lookup(a, t)) {
                        Ok(result) => json!({"name":job["name"],"result":result}),
                        Err(error) => json!({"name":job["name"],"error":error}),
                    },
                );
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
            Tool::Call
                if !ddm_core::references::valid_ident(&args.class)
                    || !ddm_core::references::valid_ident(&args.query) =>
            {
                return Err("class and query must be identifiers".into())
            }
            Tool::Check if args.query.is_empty() || args.class.is_empty() => {
                return Err("class and query required".into())
            }
            _ => {}
        }
        if matches!(tool, Tool::Refs) && !ddm_core::references::valid_ident(&args.query) {
            return Err("query must be a method identifier".into());
        }
        let roots = &self.roots;
        let path = &args.path;
        let limit = args.limit;
        let resolve = || ddm_core::source::resolve(roots, path);
        let git_refresh = matches!(tool, Tool::Changed | Tool::Review);
        let scope = match tool {
            Tool::Read => return ddm_core::source::read_source(roots, path, args.from, args.to),
            Tool::Audit => return ddm_core::audits::audit_mod(roots, path, limit),
            Tool::Assets => return ddm_core::audits::asset_audit(roots, path, limit, &args.prefix),
            Tool::Release => {
                return ddm_core::audits::release_check(roots, path, limit, &args.workshop_id)
            }
            Tool::Logs => return ddm_core::logs::analyze_logs(roots, path, limit),
            Tool::Diagnose if path.is_empty() || path == "." => {
                return Err("path to a log file is required".into())
            }
            Tool::Validate => Some(resolve()?),
            Tool::Changed | Tool::Review => {
                let root = resolve()?;
                if !root.join(".git").exists() {
                    return Err("path must be a Git working-tree root".into());
                }
                None
            }
            Tool::Callsite => {
                if path.is_empty() || !(1..=100_000_000).contains(&args.from) {
                    return Err("path and valid from line required".into());
                }
                Some(resolve()?)
            }
            Tool::Impact
                if !ddm_core::references::valid_ident(&args.class) || args.class.len() > 256 =>
            {
                return Err("class must be an identifier".into())
            }
            Tool::Map | Tool::Symbols if !path.is_empty() => Some(resolve()?),
            Tool::Refs | Tool::Impact if !path.is_empty() && path != "." => Some(resolve()?),
            _ => None,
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
        if explicit || git_refresh || !self.snapshot.lock().unwrap().fresh() {
            let _guard = self.writer.lock().unwrap();
            let mut state = self.snapshot.lock().unwrap();
            if explicit || git_refresh || !state.fresh() {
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
            Tool::Stats
            | Tool::Refresh
            | Tool::Batch
            | Tool::Read
            | Tool::Logs
            | Tool::Audit
            | Tool::Assets
            | Tool::Release => unreachable!(),
            Tool::Validate => index.validate_enforce(scope.as_deref().unwrap(), limit)?,
            Tool::Changed => {
                let result = index.validate_changed(roots, path, limit)?;
                if let Some(rows) = result["results"].as_array() {
                    let count = rows
                        .iter()
                        .filter(|r| matches!(r["status"].as_str(), Some("checked" | "not_indexed")))
                        .count();
                    self.lookups.fetch_add(count as u64, Ordering::Relaxed);
                }
                return Ok(result);
            }
            Tool::Review => return index.review_diff(roots, path, limit),
            Tool::Impact => {
                index.impact_analysis(&args.class, &args.query, scope.as_deref(), limit)?
            }
            Tool::Callsite => {
                index.resolve_callsite(scope.as_deref().unwrap(), args.from, &args.query, limit)?
            }
            Tool::Diagnose => index.diagnose_log(roots, path, limit)?,
            Tool::Map => index.project_map(roots, scope.as_deref(), limit),
            Tool::Context => index.get_context(context.as_ref().unwrap())?,
            Tool::Dependencies => {
                return index.dependencies(&args.class, limit).map_err(String::from)
            }
            Tool::Call => index.check_call(
                &args.class,
                &args.query,
                args.argc,
                args.argument_types,
                limit,
            )?,
            Tool::Symbols => index.scoped_symbols(
                &args.query,
                &args.kind,
                limit,
                args.offset,
                args.budget_bytes,
                (&args.class, scope.as_deref()),
            )?,
            Tool::Refs => index.scoped_references(&args.query, limit, scope.as_deref())?,
            Tool::Class | Tool::Method => index.find(
                &args.query,
                matches!(tool, Tool::Method),
                &args.class,
                args.exact,
                limit,
            )?,
            Tool::Describe => index.describe(&args.class, limit)?,
            Tool::Inheritance => index.inheritance(&args.class, limit)?,
            Tool::Check => {
                return index
                    .check_method(&args.class, &args.query)
                    .map_err(String::from)
            }
        };
        self.lookups.fetch_add(1, Ordering::Relaxed);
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
    let protocol: Value = serde_json::from_str(include_str!("protocol.json"))?;
    let native = Arc::new(Session {
        roots,
        lookups: AtomicU64::new(0),
        snapshot: Mutex::default(),
        writer: Mutex::new(()),
    });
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
        let Ok(req) = serde_json::from_slice::<Value>(&buf) else {
            send(
                json!({"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"Parse error"}}),
            )?;
            continue;
        };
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
            continue;
        };
        if method != "tools/call" {
            if let Some(template) = protocol.get(method) {
                let mut result = template.clone();
                if method == "initialize" {
                    let version = &req["params"]["protocolVersion"];
                    if matches!(
                        version.as_str(),
                        Some("2024-11-05" | "2025-03-26" | "2025-06-18" | "2025-11-25")
                    ) {
                        result["protocolVersion"] = version.clone();
                    }
                }
                send(json!({"jsonrpc":"2.0","id":id,"result":result}))?;
            } else {
                send(
                    json!({"jsonrpc":"2.0","id":id,"error":{"code":-32601,"message":"Method not found"}}),
                )?;
            }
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
        let job = native_request(&req["params"]);
        let session = native.clone();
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
                job.and_then(|(args,tool)|session.lookup(args,tool)).and_then(compact)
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
    while let Some(done) = tasks.join_next().await {
        done.map_err(io::Error::other)??
    }
    Ok(ExitCode::SUCCESS)
}

fn exit_code(status: std::process::ExitStatus) -> ExitCode {
    ExitCode::from(status.code().unwrap_or(1) as u8)
}

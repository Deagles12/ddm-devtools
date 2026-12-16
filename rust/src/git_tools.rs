use crate::{parser, source, Index, MAX_FILE};
use serde::Serialize;
use serde_json::{json, Value};
use std::{
    collections::{BTreeSet, HashMap},
    io::{Read, Write},
    path::{Component, Path, PathBuf},
    process::{Command, Stdio},
    sync::mpsc,
    thread,
    time::{Duration, Instant},
};

fn git(root: &Path, args: &[&str], input: &str, cap: u64) -> Result<Vec<u8>, String> {
    let mut cmd = Command::new("git");
    for (k, _) in std::env::vars_os() {
        if k.to_string_lossy().to_ascii_uppercase().starts_with("GIT_") {
            cmd.env_remove(k);
        }
    }
    let mut child = cmd
        .args(["--no-optional-locks", "-c", "core.fsmonitor=false", "-C"])
        .arg(root)
        .args(args)
        .env("GIT_TERMINAL_PROMPT", "0")
        .env("GIT_LITERAL_PATHSPECS", "1")
        .env("GIT_NO_REPLACE_OBJECTS", "1")
        .env("GIT_NO_LAZY_FETCH", "1")
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
        .map_err(|e| e.to_string())?;
    let mut stdin = child.stdin.take().unwrap();
    let stdout = child.stdout.take().unwrap();
    let input = input.to_owned();
    let (tx, rx) = mpsc::sync_channel(1);
    // Batch input is bounded by 20 hexadecimal object IDs.
    thread::spawn(move || {
        let mut bytes = Vec::new();
        let result = stdin.write_all(input.as_bytes()).and_then(|_| {
            drop(stdin);
            stdout.take(cap + 1).read_to_end(&mut bytes)
        });
        let _ = tx.send(result.map(|_| bytes));
    });
    let deadline = Instant::now() + Duration::from_secs(if args[0] == "status" { 15 } else { 30 });
    let result = (|| {
        let bytes = rx
            .recv_timeout(deadline.saturating_duration_since(Instant::now()))
            .map_err(|_| "timed out reading output")?
            .map_err(|_| "unreadable output")?;
        if bytes.len() as u64 > cap {
            return Err("output exceeds limit");
        }
        loop {
            if let Some(exit) = child.try_wait().map_err(|_| "wait failed")? {
                return if exit.success() {
                    Ok(bytes)
                } else {
                    Err("failed")
                };
            }
            if Instant::now() >= deadline {
                return Err("timed out");
            }
            thread::sleep(Duration::from_millis(3));
        }
    })();
    if result.is_err() {
        let _ = child.kill();
        let _ = child.wait();
    }
    result.map_err(|e| format!("git {} {e}", args[0]))
}
fn root(roots: &[PathBuf], path: &str) -> Result<PathBuf, String> {
    let root = source::resolve(roots, path)?;
    if !root.join(".git").exists() {
        return Err("path must be a Git working-tree root".into());
    }
    Ok(root)
}
fn local(name: &str) -> bool {
    !name.is_empty()
        && Path::new(name)
            .components()
            .all(|c| matches!(c, Component::Normal(_)))
        && (!cfg!(windows) || !name.contains(['\\', ':']))
}
fn changes(root: &Path) -> Result<Vec<(String, String)>, String> {
    let data = git(
        root,
        &[
            "status",
            "--porcelain=v1",
            "-z",
            "--untracked-files=all",
            "--no-renames",
            "--ignore-submodules=all",
        ],
        "",
        2 << 20,
    )?;
    let mut files = Vec::new();
    if !data.is_empty() && data.last() != Some(&0) {
        return Err("incomplete Git status".into());
    }
    for line in std::str::from_utf8(&data)
        .map_err(|_| "non-UTF8 Git path")?
        .split_terminator('\0')
    {
        if line.len() < 4
            || line.as_bytes()[2] != b' '
            || !line.as_bytes()[..2].is_ascii()
            || line[..2].contains(['R', 'C'])
        {
            return Err("unsupported Git status entry".into());
        }
        files.push((line[3..].to_owned(), line[..2].to_owned()))
    }
    files.sort_unstable();
    Ok(files)
}
fn oid(id: &str) -> bool {
    matches!(id.len(), 40 | 64) && id.bytes().all(|c| c.is_ascii_hexdigit())
}

#[derive(Serialize)]
#[serde(rename_all = "PascalCase")]
struct Decl {
    class: String,
    kind: &'static str,
    name: String,
    signature: String,
    line: usize,
}
fn declarations(text: &str, path: &Path) -> Result<Vec<Decl>, String> {
    if !crate::validate::issues(text, path).is_empty() {
        return Err("source has lexical or delimiter diagnostics".into());
    }
    let mut out = Vec::new();
    for class in parser::parse(text, &path.to_string_lossy(), "") {
        out.push(Decl {
            class: class.name.clone(),
            kind: if class.modded {
                "modded_class"
            } else {
                "class"
            },
            name: class.name.clone(),
            signature: class.base,
            line: class.line,
        });
        for m in class.methods {
            let signature = parser::lex(m.signature.as_bytes())
                .iter()
                .map(|t| String::from_utf8_lossy(t.text))
                .collect::<Vec<_>>()
                .join(" ");
            out.push(Decl {
                class: class.name.clone(),
                kind: "method",
                name: m.name,
                signature,
                line: m.line,
            });
        }
    }
    Ok(out)
}
impl Decl {
    fn key(&self) -> (&str, &str, &str, &str) {
        (&self.class, self.kind, &self.name, &self.signature)
    }
}
fn difference<'a>(a: &'a [Decl], b: &[Decl]) -> Vec<&'a Decl> {
    let mut counts = HashMap::new();
    for d in b {
        *counts.entry(d.key()).or_insert(0usize) += 1
    }
    a.iter()
        .filter(|d| match counts.get_mut(&d.key()) {
            Some(n) if *n > 0 => {
                *n -= 1;
                false
            }
            _ => true,
        })
        .collect()
}

type Sources = HashMap<String, Result<Vec<Decl>, String>>;
fn old_sources(root: &Path, head: &str, names: &[&str]) -> Result<Sources, String> {
    let mut out = Sources::new();
    let mut blobs = Vec::new();
    if names.is_empty() {
        return Ok(out);
    }
    let mut args = vec!["ls-tree", "--full-tree", "-l", "-z", head, "--"];
    args.extend_from_slice(names);
    let tree = git(root, &args, "", 2 << 20)?;
    if !tree.is_empty() && tree.last() != Some(&0) {
        return Err("invalid Git tree output".into());
    }
    for row in std::str::from_utf8(&tree)
        .map_err(|_| "invalid Git tree encoding")?
        .split_terminator('\0')
    {
        let (meta, path) = row.split_once('\t').ok_or("invalid Git tree entry")?;
        if !names.contains(&path) {
            continue;
        }
        let fields = meta.split_ascii_whitespace().collect::<Vec<_>>();
        match fields.as_slice() {
            ["100644" | "100755", "blob", id, size] if oid(id) => {
                if let Ok(n @ 0..=MAX_FILE) = size.parse::<u64>() {
                    blobs.push((path, *id, n));
                } else {
                    out.insert(
                        path.into(),
                        Err("HEAD source exceeds size limit or has invalid size".into()),
                    );
                }
            }
            _ => {
                out.insert(path.into(), Err("unsupported Git tree entry".into()));
            }
        }
    }
    let mut remaining = blobs.as_slice();
    while !remaining.is_empty() {
        let mut cap = 0;
        let mut input = String::new();
        let mut count = 0;
        for &(_, id, n) in remaining {
            if cap + n > MAX_FILE {
                break;
            }
            cap += n + 128;
            input.push_str(id);
            input.push('\n');
            count += 1;
        }
        let (group, rest) = remaining.split_at(count);
        remaining = rest;
        let data = git(root, &["cat-file", "--batch"], &input, cap)?;
        let mut tail = data.as_slice();
        for &(path, id, n) in group {
            let header = format!("{id} blob {n}\n");
            let body = tail
                .strip_prefix(header.as_bytes())
                .ok_or("invalid Git batch header")?;
            if body.get(n as usize) != Some(&b'\n') {
                return Err("invalid Git batch length".into());
            }
            tail = &body[n as usize + 1..];
            out.insert(
                path.into(),
                std::str::from_utf8(&body[..n as usize])
                    .map_err(|_| "not UTF-8 source".to_owned())
                    .and_then(|s| declarations(s, &root.join(path))),
            );
        }
        if !tail.is_empty() {
            return Err("unexpected Git batch data".into());
        }
    }
    Ok(out)
}

fn scripts(files: &[(String, String)], limit: i64) -> (usize, Vec<(&str, &str)>) {
    let mut rows = Vec::new();
    let mut total = 0;
    for (name, status) in files {
        if !name.to_ascii_lowercase().ends_with(".c") {
            continue;
        }
        total += 1;
        if rows.len() < 20 && (limit <= 0 || rows.len() < limit as usize) {
            rows.push((name.as_str(), status.as_str()))
        }
    }
    (total, rows)
}

impl Index {
    pub fn validate_changed(
        &self,
        roots: &[PathBuf],
        path: &str,
        limit: i64,
    ) -> Result<Value, String> {
        let root = root(roots, path)?;
        let files = changes(&root)?;
        let (total, selected) = scripts(&files, limit);
        let mut rows = Vec::new();
        let mut checked = 0;
        for (name, status) in selected {
            let mut row =
                json!({"path":name,"git_status":status,"status":"missing_or_outside_root"});
            if local(name) {
                if let Ok(p) = source::resolve(std::slice::from_ref(&root), name) {
                    match self.validate_enforce(&p, 5) {
                        Ok(v) if v["files_checked"] == 1 => {
                            row["status"] = json!("checked");
                            row["diagnostics"] = v["findings"].clone();
                            row["total_findings"] = v["total_findings"].clone();
                            checked += 1;
                        }
                        Ok(_) => row["status"] = json!("not_indexed"),
                        Err(_) => row["status"] = json!("not_tested"),
                    }
                }
            }
            rows.push(row)
        }
        Ok(
            json!({"root":root,"changed_files":files.len(),"changed_scripts":total,"checked_scripts":checked,"results":rows,"truncated":total>rows.len(),"note":"Working-tree staged, unstaged and untracked scripts only. Deleted files and transitive callers are not validated. Advisory diagnostics, not compilation."}),
        )
    }
    pub fn review_diff(&self, roots: &[PathBuf], path: &str, limit: i64) -> Result<Value, String> {
        let root = root(roots, path)?;
        let h = git(&root, &["rev-parse", "--verify", "HEAD"], "", 128)
            .map_err(|e| format!("review requires an existing HEAD commit: {e}"))?;
        let head = std::str::from_utf8(&h)
            .map_err(|_| "invalid HEAD object ID")?
            .trim();
        if !oid(head) {
            return Err("invalid HEAD object ID".into());
        }
        let files = changes(&root)?;
        let (total, selected) = scripts(&files, limit);
        let names = selected
            .iter()
            .map(|x| x.0)
            .filter(|n| local(n))
            .collect::<Vec<_>>();
        // Keep literal path arguments below Windows command-line limits.
        let mut old = Sources::new();
        let mut remaining = names.as_slice();
        while !remaining.is_empty() {
            let mut bytes = 0;
            let mut count = 0;
            for name in remaining {
                bytes += name.len() + 3;
                if count > 0 && bytes > 8000 {
                    break;
                }
                count += 1;
            }
            let (group, rest) = remaining.split_at(count);
            match old_sources(&root, head, group) {
                Ok(batch) => old.extend(batch),
                Err(e) => {
                    for name in group {
                        old.insert((*name).to_owned(), Err(e.clone()));
                    }
                }
            }
            remaining = rest;
        }
        let mut rows = Vec::new();
        let mut checked = 0;
        for (name, status) in selected {
            let mut row = json!({"path":name,"git_status":status,"status":"not_tested"});
            match self.compare(&root, name, old.remove(name), &mut row) {
                Ok(()) => {
                    checked += 1;
                    row["status"] = json!("checked")
                }
                Err(e) => row["reason"] = json!(e),
            }
            rows.push(row)
        }
        crate::trim_rows(
            json!({"root":root,"head":head,"changed_scripts":total,"checked_scripts":checked,"results":rows,"results_truncated":total>rows.len(),"note":"HEAD versus current working-tree source; staged-only content is not compared separately. Added/removed declarations are lexical differences, not proof of API incompatibility. Reference candidates can include unrelated methods and declarations. Fields, macros and global functions are not compared."}),
            &["results"],
        )
    }
    fn compare(
        &self,
        root: &Path,
        name: &str,
        old: Option<Result<Vec<Decl>, String>>,
        row: &mut Value,
    ) -> Result<(), String> {
        if !local(name) {
            return Err("invalid relative path".into());
        }
        let path = root.join(name);
        let before = old.transpose().map_err(|e| format!("HEAD: {e}"))?;
        let after = match path.symlink_metadata() {
            Ok(meta) if meta.is_file() => {
                let p = source::resolve(&[root.to_owned()], name)
                    .map_err(|_| "not an in-scope regular source file")?;
                let current =
                    source::read_text(&p).map_err(|_| "source unreadable or oversized")?;
                declarations(&current, &p).map_err(|e| format!("working tree: {e}"))?
            }
            Ok(_) => return Err("not an in-scope regular source file".into()),
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => {
                if before.is_none() {
                    return Err("no source in HEAD or working tree".into());
                }
                Vec::new()
            }
            Err(_) => return Err("source metadata unavailable".into()),
        };
        let before = before.unwrap_or_default();
        let removed = difference(&before, &after);
        let added = difference(&after, &before);
        row["removed_total"] = json!(removed.len());
        row["added_total"] = json!(added.len());
        row["removed"] = json!(removed[..removed.len().min(10)]);
        row["added"] = json!(added[..added.len().min(10)]);
        row["declarations_truncated"] = json!(removed.len() > 10 || added.len() > 10);
        let names = removed
            .iter()
            .filter(|d| d.kind == "method")
            .map(|d| d.name.as_str())
            .collect::<BTreeSet<_>>();
        row["reference_methods_truncated"] = json!(names.len() > 10);
        let mut refs = Vec::new();
        for k in names.into_iter().take(10) {
            let mut count = 0;
            let mut samples = Vec::new();
            for &(i, j) in self.refs.get(&k.to_ascii_lowercase()).into_iter().flatten() {
                let file = &self.files[i];
                let r = &file.refs[j];
                if r.symbol != k {
                    continue;
                }
                count += 1;
                if samples.len() < 3 {
                    let mut v =
                        json!({"file":file.path,"line":r.line,"kind":r.kind,"symbol":r.symbol});
                    if !r.receiver.is_empty() {
                        v["receiver"] = json!(r.receiver)
                    }
                    samples.push(v);
                }
            }
            refs.push(json!({"method":k,"lexical_candidates":count,"samples":samples}));
        }
        row["reference_candidates"] = Value::Array(refs);
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs;
    #[test]
    fn overload_difference() {
        let parse = |s| declarations(s, Path::new("a.c")).unwrap();
        let a = parse("class A { void F(int n) {} void F(float n) {} }");
        let b = parse("class A { void F( float n ) { Print(1); } void F(string n) {} }");
        assert_eq!(difference(&a, &b).len(), 1);
        assert_eq!(difference(&b, &a).len(), 1);
        assert!(!local("../escape.c"));
        assert!(!oid("HEAD"));
    }
    #[test]
    fn working_tree() {
        if Command::new("git").arg("--version").output().is_err() {
            return;
        }
        let dir = std::env::temp_dir().join(format!(
            "ddm-git-{}-{}",
            std::process::id(),
            std::time::SystemTime::now()
                .duration_since(std::time::UNIX_EPOCH)
                .unwrap()
                .as_nanos()
        ));
        fs::create_dir(&dir).unwrap();
        let r = dunce::canonicalize(&dir).unwrap();
        let roots = std::slice::from_ref(&r);
        let run = |args: &[&str]| git(&r, args, "", 65536).unwrap();
        run(&["init"]);
        fs::create_dir(r.join("nested")).unwrap();
        let deleted = r.join("nested/with space[1].c");
        fs::write(&deleted, "class Deleted {}").unwrap();
        fs::write(r.join("api.c"), "class A { void F(int n) {} }").unwrap();
        run(&["add", "."]);
        run(&[
            "-c",
            "user.name=Test",
            "-c",
            "user.email=test@example.invalid",
            "-c",
            "commit.gpgsign=false",
            "commit",
            "-m",
            "initial",
        ]);
        fs::write(r.join("api.c"), "class A { void F(string n) {} }").unwrap();
        fs::write(r.join("new.c"), "class NewClass {}").unwrap();
        fs::remove_file(deleted).unwrap();
        let index = Index::build(roots).unwrap();
        let v = index.review_diff(roots, ".", 0).unwrap();
        assert_eq!(v["checked_scripts"], 3, "{v}");
        assert_eq!(v["results"][0]["removed_total"], 1);
        assert_eq!(v["results"][1]["removed_total"], 1);
        assert_eq!(v["results"][2]["added_total"], 1);
        assert!(index.review_diff(roots, "nested", 0).is_err());
        let v = index.validate_changed(roots, ".", 1).unwrap();
        assert_eq!(v["checked_scripts"], 1, "{v}");
        assert_eq!(v["truncated"], true);
        assert!(git(&r, &["rev-parse", "HEAD"], "", 1).is_err());
        fs::remove_dir_all(dir).unwrap();
    }
}

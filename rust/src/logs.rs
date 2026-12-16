use crate::{source, trim_rows, Index};
use regex::Regex;
use serde_json::{json, Value};
use std::{collections::HashMap, fs::File, io::Read, path::PathBuf, sync::LazyLock};

const MAX_LOG: u64 = 32 << 20;
static ISSUE: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"(?i-u)(\b(error|exception|fatal|warning)\b|can't compile|cannot compile|undefined (function|variable)|null pointer|script error|crash)").unwrap()
});
static STAMP: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"(?-u)^\s*(?:\d{4}[-./]\d{2}[-./]\d{2}\s+)?\d{1,2}:\d{2}:\d{2}(?:\.\d+)?\s*")
        .unwrap()
});
static FRAME: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"(?i-u)([a-z0-9_./\\:-]+\.c)\s*(?::|\(|\s+line\s+)\s*([0-9]{1,9})\)?").unwrap()
});
static FILE: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r#"(?i-u)^\s*(?:file|script)\s*:\s*['"]?([a-z0-9_./\\:-]+\.c)['"]?"#).unwrap()
});
static LINE: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"(?i-u)^\s*line\s*:\s*([0-9]{1,9})").unwrap());
static FUNCTION: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r#"(?i-u)^\s*(?:function|method)\s*:\s*['"]?([a-z0-9_:.~]+)"#).unwrap()
});

fn read_log(roots: &[PathBuf], path: &str) -> Result<(PathBuf, String), String> {
    let p = source::resolve(roots, path)?;
    let meta = p.metadata().map_err(|e| e.to_string())?;
    if !meta.is_file() {
        return Err("not a regular file".into());
    }
    if meta.len() > MAX_LOG {
        return Err(format!("file exceeds {MAX_LOG} byte limit"));
    }
    let mut bytes = Vec::with_capacity(meta.len() as usize + 1);
    File::open(&p)
        .and_then(|f| f.take(MAX_LOG + 1).read_to_end(&mut bytes))
        .map_err(|e| e.to_string())?;
    if bytes.len() as u64 > MAX_LOG {
        return Err("file exceeds limit".into());
    }
    if source::resolve(roots, path)? != p {
        return Err("log path changed".into());
    }
    let text = String::from_utf8(bytes)
        .unwrap_or_else(|e| String::from_utf8_lossy(e.as_bytes()).into_owned());
    Ok((p, text))
}

fn message(line: &str) -> &str {
    STAMP.find(line).map_or(line, |m| &line[m.end()..]).trim()
}

pub fn analyze_logs(roots: &[PathBuf], path: &str, limit: i64) -> Result<Value, String> {
    let (file, text) = read_log(roots, path)?;
    let mut groups = HashMap::new();
    let mut total = 0;
    for (i, line) in text.split('\n').enumerate() {
        if !ISSUE.is_match(line) {
            continue;
        }
        total += 1;
        let msg = message(line);
        let key = if msg.len() > 1000 {
            msg.chars().take(500).collect::<String>() + "…"
        } else {
            msg.to_owned()
        };
        let group = groups.entry(key).or_insert((0, i + 1, i + 1));
        group.0 += 1;
        group.2 = i + 1;
    }
    let mut rows: Vec<_> = groups.into_iter().collect();
    rows.sort_unstable_by_key(|(_, (count, first, _))| (std::cmp::Reverse(*count), *first));
    let unique = rows.len();
    let limit = if limit <= 0 {
        20
    } else {
        limit.min(100) as usize
    };
    let rows:Vec<_>=rows.into_iter().take(limit).map(|(msg,(count,first,last))|json!({"message":msg,"count":count,"first_line":first,"last_line":last})).collect();
    Ok(
        json!({"file":file,"matching_lines":total,"unique_messages":unique,"groups":rows,"note":"Keyword-based triage, not proof of root cause"}),
    )
}

#[derive(Default)]
struct Event {
    line: usize,
    message: String,
    file: String,
    source_line: i64,
    function: String,
}
fn parse(text: &str, limit: usize) -> (Vec<Event>, usize) {
    let mut events = Vec::new();
    let mut total = 0;
    for (i, line) in text.split('\n').enumerate() {
        if ISSUE.is_match(line) {
            total += 1;
            if total <= limit {
                let msg = message(line);
                let message = match msg.char_indices().nth(400) {
                    Some((end, _)) => msg[..end].to_owned() + "…",
                    None => msg.to_owned(),
                };
                events.push(Event {
                    line: i + 1,
                    message,
                    ..Default::default()
                });
            }
        }
        let Some(e) = events.last_mut() else { continue };
        if total > limit || i + 1 - e.line > 12 {
            continue;
        }
        if e.source_line == 0 {
            if let Some(m) = FRAME.captures(line) {
                e.file = m[1].into();
                e.source_line = m[2].parse().unwrap();
            }
        }
        if e.file.is_empty() {
            if let Some(m) = FILE.captures(line) {
                e.file = m[1].into()
            }
        }
        if e.source_line == 0 {
            if let Some(m) = LINE.captures(line) {
                e.source_line = m[1].parse().unwrap()
            }
        }
        if e.function.is_empty() {
            if let Some(m) = FUNCTION.captures(line) {
                e.function = m[1].into()
            }
        }
    }
    (events, total)
}

fn normalized(p: &str) -> String {
    p.replace('\\', "/").trim_matches('/').to_lowercase()
}
fn score(a: &str, b: &str) -> usize {
    if a.is_empty() || b.is_empty() {
        return 0;
    }
    if a == b {
        return 100000;
    }
    a.rsplit('/')
        .zip(b.rsplit('/'))
        .take_while(|(x, y)| x == y)
        .count()
}
impl Index {
    pub fn diagnose_log(&self, roots: &[PathBuf], path: &str, limit: i64) -> Result<Value, String> {
        if path.is_empty() || path == "." {
            return Err("path to a log file is required".into());
        }
        let (file, text) = read_log(roots, path)?;
        let (events, total) = parse(
            &text,
            if limit <= 0 {
                20
            } else {
                limit.min(20) as usize
            },
        );
        let mut rows = Vec::new();
        for e in events {
            let mut row = json!({"log_line":e.line,"message":e.message,"source_status":"no_frame"});
            if !e.function.is_empty() {
                row["function"] = json!(e.function)
            }
            if !e.file.is_empty() {
                row["reported_file"] = json!(e.file);
                row["reported_line"] = json!(e.source_line);
                // Log paths are untrusted hints. Only open paths supplied by the index.
                let hint = normalized(&e.file);
                let name = hint.rsplit('/').next().unwrap();
                let mut best = 0;
                let mut count = 0;
                let mut matches = Vec::new();
                for src in &self.files {
                    if !src
                        .path
                        .file_name()
                        .is_some_and(|s| s.to_string_lossy().to_lowercase() == name)
                    {
                        continue;
                    }
                    let rank = score(&hint, &normalized(&src.path.to_string_lossy()));
                    if rank == 0 || rank < best {
                        continue;
                    }
                    if rank > best {
                        best = rank;
                        count = 0;
                        matches.clear()
                    }
                    count += 1;
                    if matches.len() < 5 {
                        matches.push(&src.path)
                    }
                }
                match count {
                    0 => row["source_status"] = json!("not_indexed"),
                    1 => {
                        row["source_status"] = json!("matched_path_candidate");
                        row["source_file"] = json!(matches[0]);
                        row["path_match_score"] = json!(best);
                        let n = e.source_line;
                        if (1..100000000).contains(&n) {
                            match source::read_source(
                                roots,
                                &matches[0].to_string_lossy(),
                                (n - 3).max(1),
                                n + 3,
                            ) {
                                Ok(v) if v["total_lines"].as_i64().unwrap_or_default() >= n => {
                                    row["source"] = v["lines"].clone()
                                }
                                _ => row["source_status"] = json!("line_unavailable"),
                            }
                        }
                    }
                    _ => {
                        row["source_status"] = json!("ambiguous");
                        row["candidates"] = json!(matches);
                        row["candidate_count"] = json!(count);
                    }
                }
            }
            rows.push(row);
        }
        trim_rows(
            json!({"file":file,"matching_lines":total,"events":rows,"events_truncated":total>rows.len(),"skipped_files":self.stats.skipped,"note":"Log keyword and path correlation only. Repeated or cascading errors are not automatically proven root causes. Source revisions may differ from the running game."}),
            &["events"],
        )
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn frame_association() {
        let (events,total)=parse("12:00:00 Error\r\nFile: 'X.c'\nLine: 7\nMethod: '~X'\nwarning Scripts\\Y.c(4)\nFatal Z.c:5\nFunction: Wrong",2);
        assert_eq!(total, 3);
        assert_eq!(events[0].message, "Error");
        assert_eq!(events[0].file, "X.c");
        assert_eq!(events[0].source_line, 7);
        assert_eq!(events[0].function, "~X");
        assert_eq!(events[1].file, r"Scripts\Y.c");
        assert_eq!(events[1].source_line, 4);
        assert!(events[1].function.is_empty());
        assert_eq!(score(&normalized(&events[1].file), "mod/scripts/y.c"), 2);
    }
    #[test]
    fn grouping_and_guards() {
        let dir = std::env::temp_dir().join(format!("ddm-logs-{}", std::process::id()));
        std::fs::create_dir(&dir).unwrap();
        let roots = [dunce::canonicalize(&dir).unwrap()];
        let path = dir.join("test.log");
        std::fs::write(
            &path,
            "warning\n01:00:00 Error\n2026-01-01 1:02:03.456 Error\n",
        )
        .unwrap();
        let result = analyze_logs(&roots, "test.log", 1).unwrap();
        assert_eq!(
            result["groups"],
            json!([{"message":"Error","count":2,"first_line":2,"last_line":3}])
        );
        assert_eq!(result["unique_messages"], 2);
        assert!(analyze_logs(&roots, "..", 1).is_err());
        assert!(analyze_logs(&roots, ".", 1).is_err());
        File::create(&path).unwrap().set_len(MAX_LOG + 1).unwrap();
        assert!(analyze_logs(&roots, "test.log", 1)
            .unwrap_err()
            .contains("byte limit"));
        std::fs::remove_file(path).unwrap();
        std::fs::remove_dir(dir).unwrap();
    }
}

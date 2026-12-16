//! Shared root checks and bounded reads for context and explicit source requests.
use crate::{Index, MAX_FILE};
use serde_json::{json, Value};
use std::{
    collections::BTreeMap,
    fs::File,
    io::Read,
    path::{Path, PathBuf},
};

pub fn resolve(roots: &[PathBuf], path: &str) -> Result<PathBuf, String> {
    let p = roots.first().ok_or("missing roots")?.join(path);
    let canonical = dunce::canonicalize(p).map_err(|e| e.to_string())?;
    if !roots.iter().any(|r| canonical.starts_with(r)) {
        return Err("path outside configured roots".into());
    }
    Ok(canonical)
}

pub(crate) fn read_text(path: &Path) -> Result<String, String> {
    let check = || {
        if dunce::canonicalize(path).map_err(|e| e.to_string())? != path {
            return Err("source path changed".to_owned());
        }
        Ok(())
    };
    check()?;
    let metadata = path.metadata().map_err(|e| e.to_string())?;
    if !metadata.is_file() {
        return Err("not a regular file".into());
    }
    if metadata.len() > MAX_FILE {
        return Err(format!("file exceeds {MAX_FILE} byte limit"));
    }
    let mut bytes = Vec::with_capacity(metadata.len() as usize + 1);
    File::open(path)
        .and_then(|f| f.take(MAX_FILE + 1).read_to_end(&mut bytes))
        .map_err(|e| e.to_string())?;
    check()?;
    if bytes.len() as u64 > MAX_FILE {
        return Err("file exceeds limit".into());
    }
    String::from_utf8(bytes).map_err(|_| "not UTF-8 text".into())
}

pub(crate) fn numbered(text: &str, from: usize, to: usize) -> Vec<(usize, String)> {
    let mut lines = Vec::new();
    let mut bytes = 0;
    for (i, line) in text.split('\n').enumerate().take(to).skip(from - 1) {
        let mut s = format!("{}: {}", i + 1, line.trim_end_matches('\r'));
        if s.len() > 2000 {
            s = s.chars().take(1000).collect();
            s.push_str(" [line truncated]")
        }
        bytes += s.len();
        if bytes > 12000 {
            break;
        }
        lines.push((i + 1, s));
    }
    lines
}

pub fn read_source(roots: &[PathBuf], path: &str, from: i64, to: i64) -> Result<Value, String> {
    let file = resolve(roots, path)?;
    let text = read_text(&file)?;
    let total = text.split('\n').count();
    let from = from.max(1) as usize;
    if from > total {
        return Err("start beyond end of file".into());
    }
    let to = if to < from as i64 {
        from + 39
    } else {
        (to as usize).min(from + 199)
    }
    .min(total);
    let lines: Vec<_> = numbered(&text, from, to)
        .into_iter()
        .map(|(_, s)| s)
        .collect();
    let actual = from - 1 + lines.len();
    Ok(
        json!({"file":file,"from":from,"to":actual,"total_lines":total,"lines":lines,"truncated":actual<to}),
    )
}

impl Index {
    pub fn project_map(&self, roots: &[PathBuf], scope: Option<&Path>, limit: i64) -> Value {
        let limit = if limit <= 0 {
            20
        } else {
            limit.min(100) as usize
        };
        let mut groups = BTreeMap::new();
        for f in &self.files {
            if scope.is_some_and(|p| !f.path.starts_with(p)) {
                continue;
            }
            let Some(root) = roots.iter().find(|p| f.path.starts_with(p)) else {
                continue;
            };
            let module = crate::parser::module(f.path.to_str().unwrap_or_default());
            let counts = groups.entry((root, module)).or_insert([0usize; 3]);
            counts[0] += 1;
            counts[1] += f.classes.len();
            counts[2] += f.classes.iter().map(|c| c.methods.len()).sum::<usize>();
        }
        let total = groups.len();
        let rows:Vec<_>=groups.into_iter().take(limit).map(|((root,module),[files,classes,methods])|{
            json!({"Root":root,"Module":module,"Files":files,"Classes":classes,"Methods":methods})
        }).collect();
        json!({"groups":rows,"total_groups":total,"truncated":total>rows.len(),"skipped_files":self.counts().skipped,
            "note":"Source inventory grouped by configured root and script module."})
    }
}

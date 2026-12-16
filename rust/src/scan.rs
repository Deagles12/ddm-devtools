use super::{parser, references::Reference, Class, Index, MAX_FILE};
use rayon::prelude::*;
use sha2::{Digest, Sha256};
use std::{
    collections::BTreeMap,
    fs::File,
    io::{self, Read},
    path::{Path, PathBuf},
    sync::Arc,
    time::SystemTime,
};
use walkdir::WalkDir;

pub(super) struct Source {
    pub path: PathBuf,
    len: u64,
    modified: SystemTime,
    pub classes: Vec<Arc<Class>>,
    pub hash: [u8; 32],
    pub regions: Vec<Vec<Option<parser::Region>>>,
    pub relative: String,
    pub refs: Box<[Reference]>,
    pub truncated: bool,
    pub issues: Vec<crate::validate::Finding>,
}

fn skip(path: &Path) -> bool {
    matches!(
        path.file_name()
            .unwrap_or_default()
            .to_string_lossy()
            .to_ascii_lowercase()
            .as_str(),
        ".git" | ".svn" | ".hg" | "node_modules" | "__pycache__" | ".venv" | "target"
    )
}

fn read(
    path: &Path,
    root: &Path,
    first_root: &Path,
    previous: Option<&Arc<Source>>,
) -> io::Result<(Arc<Source>, bool)> {
    if dunce::canonicalize(path)? != path || !path.starts_with(root) {
        return Err(io::Error::other("source path changed"));
    }
    let before = path.metadata()?;
    let len = before.len();
    let modified = before.modified()?;
    if !before.is_file() || len > MAX_FILE {
        return Err(io::Error::other(
            "not a regular source file or exceeds size limit",
        ));
    }
    if let Some(old) = previous {
        if old.len == len && old.modified == modified {
            return Ok((old.clone(), true));
        }
    }
    let mut bytes = Vec::with_capacity(len as usize + 1);
    File::open(path)?
        .take(MAX_FILE + 1)
        .read_to_end(&mut bytes)?;
    let source = std::str::from_utf8(&bytes)
        .map_err(|_| io::Error::other("unreadable, oversized or non-UTF-8 source"))?;
    let (classes, refs, truncated, regions, issues) =
        parser::parse_file_with_regions(source, &path.to_string_lossy(), &root.to_string_lossy());
    let after = path.metadata()?;
    if len != bytes.len() as u64
        || len != after.len()
        || modified != after.modified()?
        || dunce::canonicalize(path)? != path
    {
        return Err(io::Error::other(
            "source changed during indexing; retry refresh",
        ));
    }
    Ok((
        Arc::new(Source {
            path: path.into(),
            hash: Sha256::digest(&bytes).into(),
            regions,
            issues,
            relative: pathdiff::diff_paths(path, first_root)
                .unwrap_or_default()
                .to_string_lossy()
                .to_lowercase(),
            len,
            modified,
            classes: classes.into_iter().map(Arc::new).collect(),
            refs: refs.into_boxed_slice(),
            truncated,
        }),
        false,
    ))
}

impl Index {
    pub fn build(roots: &[PathBuf]) -> io::Result<Self> {
        Self::refresh(roots, None)
    }
    /// Pass the last snapshot from these same canonical roots for metadata reuse.
    pub fn refresh(roots: &[PathBuf], previous: Option<&Index>) -> io::Result<Self> {
        if roots.is_empty() {
            return Err(io::Error::other("missing roots"));
        }
        let mut files = BTreeMap::new();
        let mut skipped = 0;
        let mut problems = vec![];
        let mut problem = |msg: String| {
            skipped += 1;
            if problems.len() < 20 {
                problems.push(msg)
            }
        };
        'roots: for root in roots {
            if !root.is_dir() || dunce::canonicalize(root)? != *root {
                return Err(io::Error::other("invalid root"));
            }
            for item in WalkDir::new(root)
                .follow_links(false)
                .into_iter()
                .filter_entry(|e| e.depth() == 0 || !e.file_type().is_dir() || !skip(e.path()))
            {
                let entry = match item {
                    Ok(e) => e,
                    Err(err) => {
                        problem(err.to_string());
                        continue;
                    }
                };
                if entry.file_type().is_file()
                    && entry
                        .path()
                        .extension()
                        .is_some_and(|e| e.eq_ignore_ascii_case("c"))
                {
                    if files.len() >= 100_000 {
                        problem("index file limit reached".into());
                        break 'roots;
                    }
                    files.entry(entry.into_path()).or_insert(root);
                }
            }
        }
        let jobs: Vec<_> = files.into_iter().collect();
        let results: Vec<_> = jobs
            .par_iter()
            .map(|(file, root)| {
                let old = previous.and_then(|idx| {
                    idx.files
                        .binary_search_by(|f| f.path.cmp(file))
                        .ok()
                        .map(|i| &idx.files[i])
                });
                read(file, root, &roots[0], old)
            })
            .collect();
        let mut sources = vec![];
        let mut hits = 0;
        for ((path, _), result) in jobs.into_iter().zip(results) {
            match result {
                Ok((source, hit)) => {
                    hits += usize::from(hit);
                    sources.push(source)
                }
                Err(e) => problem(format!("{}: {e}", path.display())),
            }
        }
        let mut idx = Self::from_shared(
            sources
                .iter()
                .flat_map(|f| f.classes.iter().cloned())
                .collect(),
        );
        idx.stats.files = sources.len();
        idx.stats.hits = hits;
        idx.stats.parsed = sources.len() - hits;
        idx.stats.skipped = skipped;
        idx.stats.problems = problems;
        let mut order: Vec<_> = (0..sources.len()).collect();
        order.sort_by_cached_key(|&i| sources[i].path.to_string_lossy().into_owned());
        for i in order {
            let f = &sources[i];
            idx.stats.truncated += usize::from(f.truncated);
            idx.stats.refs += f.refs.len();
            for (j, r) in f.refs.iter().enumerate() {
                idx.refs
                    .entry(r.symbol.to_ascii_lowercase())
                    .or_default()
                    .push((i, j));
            }
        }
        idx.files = sources;
        Ok(idx)
    }
}

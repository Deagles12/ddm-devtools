//! Context ranking and excerpt assembly on the published declaration snapshot.
use crate::{
    parser::{Class, Method, Region},
    references::valid_ident,
    symbols::go_size,
    Index, Source, MAX_FILE,
};
use serde_json::{json, Value};
use sha2::{Digest, Sha256};
use std::{
    cmp::Reverse,
    collections::{HashMap, HashSet},
    path::{Path, PathBuf},
};

pub struct ContextQuery<'a> {
    query: &'a str,
    terms: Vec<String>,
    exact: HashSet<String>,
    scope: Option<PathBuf>,
    limit: usize,
    budget: usize,
    adaptive: bool,
}

impl<'a> ContextQuery<'a> {
    pub fn new(
        query: &'a str,
        limit: i64,
        budget: i64,
        path: &str,
        roots: &[PathBuf],
    ) -> Result<Self, String> {
        if query.len() > 2048 {
            return Err("query exceeds 2048 bytes".into());
        }
        let mut split = String::new();
        let mut lower = false;
        for c in query.chars() {
            if lower && c.is_uppercase() {
                split.push(' ')
            }
            lower = c.is_lowercase();
            split.push(if c.is_alphanumeric() {
                c.to_lowercase().next().unwrap()
            } else {
                ' '
            });
        }
        let mut seen = HashSet::new();
        let terms: Vec<_> = split
            .split_whitespace()
            .filter(|s| s.len() >= 2 && seen.insert(*s))
            .take(24)
            .map(str::to_owned)
            .collect();
        if terms.is_empty() {
            return Err("query must contain a symbol or search terms".into());
        }
        let exact: HashSet<_> = query
            .split(|c: char| !c.is_ascii_alphanumeric() && c != '_')
            .filter(|s| s.len() > 1 && valid_ident(s))
            .map(str::to_ascii_lowercase)
            .collect();
        let adaptive = budget == 0;
        let (mut budget, mut n) = match (adaptive, exact.len(), terms.len()) {
            (false, _, _) => (budget, 20),
            (true, 1, 0..=4) => (2048, 3),
            (true, 0..=3, 0..=8) => (4096, 5),
            (true, _, 0..=12) => (6144, 8),
            _ => (12288, 12),
        };
        if limit > 0 {
            n = limit.min(32);
            if adaptive {
                budget = budget.max(512 * n).min(12288)
            }
        }
        if !(1024..=28000).contains(&budget) {
            return Err("budget_bytes must be 1024..28000".into());
        }
        let scope = if path.is_empty() {
            None
        } else {
            let canonical = crate::source::resolve(roots, path)?;
            Some(canonical)
        };
        Ok(Self {
            query,
            terms,
            exact,
            scope,
            limit: n as usize,
            budget: budget as usize,
            adaptive,
        })
    }

    fn includes(&self, p: &Path) -> bool {
        self.scope.as_ref().is_none_or(|scope| p.starts_with(scope))
    }
    fn score(&self, name: &str, path: &str) -> usize {
        let name = name.to_ascii_lowercase();
        let mut s = usize::from(self.exact.contains(&name)) * 32;
        for t in &self.terms {
            s += if name == *t {
                16
            } else if name.contains(t) {
                8
            } else if path.contains(t) {
                2
            } else {
                0
            };
        }
        s
    }
}

#[derive(Clone, Copy)]
struct Hit<'a> {
    class: &'a Class,
    method: Option<&'a Method>,
    score: usize,
    relation: &'static str,
}
impl<'a> Hit<'a> {
    fn line(&self) -> usize {
        self.method.map_or(self.class.line, |m| m.line)
    }
    fn signature(&self) -> &'a str {
        self.method.map_or("", |m| m.signature.as_str())
    }
    fn name(&self) -> &'a str {
        self.method.map_or("", |m| m.name.as_str())
    }
    fn rank(&self) -> (Reverse<usize>, &str, usize, &str, &str, &str) {
        (
            Reverse(self.score),
            &self.class.file,
            self.line(),
            &self.class.name,
            self.name(),
            self.signature(),
        )
    }
    fn identity(&self) -> (&'a str, &'a str, &'a str, &'a str, usize) {
        (
            &self.class.file,
            &self.class.name,
            self.name(),
            self.signature(),
            self.line(),
        )
    }
}

impl Index {
    fn source_for(&self, path: &str) -> Option<&Source> {
        let i = self
            .files
            .binary_search_by(|f| f.path.as_path().cmp(Path::new(path)))
            .ok()?;
        Some(&self.files[i])
    }
    fn region(&self, h: Hit<'_>) -> Option<&Region> {
        let m = h.method?;
        let f = self.source_for(&h.class.file)?;
        let i = f
            .classes
            .iter()
            .position(|c| std::ptr::eq(c.as_ref(), h.class))?;
        let j = h.class.methods.iter().position(|x| std::ptr::eq(x, m))?;
        f.regions.get(i)?.get(j)?.as_ref()
    }

    fn rank_context<'a>(&'a self, q: &ContextQuery) -> (Vec<Hit<'a>>, usize) {
        let mut hits = Vec::<Hit>::new();
        let mut total = 0;
        let mut add = |h: Hit<'a>| {
            if h.score == 0 {
                return;
            }
            total += 1;
            let at = hits.partition_point(|item| item.rank() <= h.rank());
            if at < q.limit {
                hits.insert(at, h);
                hits.truncate(q.limit)
            }
        };
        // Exact identifiers also cover compound names split into several terms.
        let mut candidates = HashSet::new();
        let mut broad = q.terms.iter().any(|s| s.len() < 3);
        if !broad {
            for lex in [&self.names, &self.methods] {
                let mut collect = |entries: &crate::Entries| {
                    for &(id, _) in entries {
                        candidates.insert(self.classes[id].file.as_str());
                    }
                };
                for word in &q.exact {
                    if let Some(ids) = lex.get(word) {
                        collect(ids)
                    }
                }
                for term in &q.terms {
                    if let Some(ids) = lex.get(term) {
                        collect(ids)
                    }
                    lex.partial(term, &mut collect);
                }
            }
            broad = candidates.len() > self.files.len() / 2;
        }
        for f in &self.files {
            if !q.includes(&f.path) {
                continue;
            }
            if !broad
                && !candidates.contains(f.path.to_string_lossy().as_ref())
                && !q.terms.iter().any(|t| f.relative.contains(t))
            {
                continue;
            }
            for class in &f.classes {
                let score = q.score(&class.name, &f.relative);
                add(Hit {
                    class,
                    score,
                    method: None,
                    relation: "",
                });
                for m in &class.methods {
                    let ms = q.score(&m.name, "");
                    if ms > 0 {
                        add(Hit {
                            class,
                            score: ms + score,
                            method: Some(m),
                            relation: "",
                        })
                    }
                }
            }
        }
        let capacity = (q.limit - hits.len()).min(6);
        if capacity > 0 && !hits.is_empty() {
            let extra = self.neighbors(q, &hits, capacity);
            total += extra.len();
            hits.extend(extra);
        }
        (hits, total)
    }

    fn neighbors<'a>(
        &'a self,
        q: &ContextQuery,
        seeds: &[Hit<'a>],
        capacity: usize,
    ) -> Vec<Hit<'a>> {
        let mut seen: HashSet<_> = seeds.iter().map(Hit::identity).collect();
        let mut out = vec![];
        for seed in seeds.iter().take(3) {
            if out.len() == capacity {
                break;
            }
            let score = (seed.score / 4).max(1);
            let mut add = |class: &'a Class, method: Option<&'a Method>, relation| {
                let h = Hit {
                    class,
                    method,
                    score,
                    relation,
                };
                if out.len() < capacity
                    && q.includes(Path::new(&class.file))
                    && seen.insert(h.identity())
                {
                    out.push(h)
                }
            };
            if let Some(region) = self.region(*seed) {
                for name in &region.calls {
                    let Some(bucket) = self.methods.get(&name.to_ascii_lowercase()) else {
                        continue;
                    };
                    let mut last = None;
                    let mut classes = 0;
                    let mut priority = 0;
                    let mut best = None;
                    for &(i, j) in bucket {
                        if last != Some(i) {
                            classes += 1;
                            last = Some(i)
                        }
                        if classes > 128 {
                            break;
                        }
                        let c = &self.classes[i];
                        let m = &c.methods[j];
                        if m.name != *name || !q.includes(Path::new(&c.file)) {
                            continue;
                        }
                        let p = if c.name == seed.class.name {
                            3
                        } else if c.name == seed.class.base {
                            2
                        } else {
                            1
                        };
                        if p > priority {
                            priority = p;
                            best = Some((c, m))
                        } else if p == priority {
                            best = None
                        }
                    }
                    if classes <= 128 {
                        if let Some((c, m)) = best {
                            add(c, Some(m), "lexical_call_candidate")
                        }
                    }
                }
            }
            if !seed.class.base.is_empty() {
                for &(id, _) in self.declarations(&seed.class.base) {
                    let c = &self.classes[id];
                    if c.name != seed.class.base {
                        continue;
                    }
                    if let Some(method) = seed.method {
                        for m in &c.methods {
                            if m.name == method.name {
                                add(c, Some(m), "base_method_candidate")
                            }
                        }
                    } else {
                        add(c, None, "explicit_base")
                    }
                }
            }
        }
        out.sort_by(|a, b| {
            (
                Reverse(a.score),
                a.relation,
                &a.class.file,
                a.line(),
                a.signature(),
            )
                .cmp(&(
                    Reverse(b.score),
                    b.relation,
                    &b.class.file,
                    b.line(),
                    b.signature(),
                ))
        });
        out
    }
}

struct Live {
    text: String,
    unchanged: bool,
}
impl Live {
    fn load(file: &Source, adaptive: bool) -> Option<Self> {
        let text = crate::source::read_text(&file.path).ok()?;
        let unchanged = adaptive && <[u8; 32]>::from(Sha256::digest(text.as_bytes())) == file.hash;
        Some(Self { text, unchanged })
    }

    fn excerpt(
        &self,
        h: Hit,
        region: Option<&Region>,
        q: &ContextQuery,
    ) -> Option<Vec<(usize, String)>> {
        let (before, after) = if q.adaptive && q.budget <= 3072 {
            (1, 3)
        } else {
            (2, 8)
        };
        let (mut from, mut to) = (h.line().saturating_sub(before).max(1), h.line() + after);
        if let Some(r) = region.filter(|_| self.unchanged) {
            from = r.from;
            to = if r.to - from <= 15 && q.budget >= 4096 {
                r.to
            } else {
                r.to.min((h.line() + 3).max(from + 7))
            };
        }
        let lines = crate::source::numbered(&self.text, from, to);
        (!lines.is_empty()).then_some(lines)
    }
}

impl Index {
    fn samples(&self, key: &str, q: &ContextQuery) -> Vec<Value> {
        let limit = match (q.adaptive, q.budget) {
            (true, 0..=3072) => 1,
            (true, 0..=6144) => 2,
            _ => 3,
        };
        self.refs
            .get(key)
            .into_iter()
            .flatten()
            .filter_map(|&(i, j)| {
                let f = &self.files[i];
                if !q.includes(&f.path) {
                    return None;
                }
                let r = &f.refs[j];
                let mut row = json!({"symbol":r.symbol,"file":f.path,"line":r.line,"kind":r.kind});
                if !r.receiver.is_empty() {
                    row["receiver"] = json!(r.receiver)
                }
                Some(row)
            })
            .take(limit)
            .collect()
    }

    /// Reuse the current filesystem snapshot. Only selected snippets are read live.
    pub fn get_context(&self, q: &ContextQuery) -> Result<Value, &'static str> {
        let (hits, total) = self.rank_context(q);
        let mut out = json!({"query":q.query,"results":[],"total_candidates":total,"truncated":false,
            "skipped_files":self.stats.skipped,"note":"Lexical matches plus bounded graph neighbors. Call edges are candidates, not resolved calls. Budget is JSON bytes, not tokens."});
        let mut used = go_size(&out);
        let mut rows = vec![];
        let mut sent = HashSet::new();
        let mut covered = HashSet::new();
        let mut cache = HashMap::<&str, Option<Live>>::new();
        let mut retained = 0;
        for h in hits {
            let c = h.class;
            let file = c.file.as_str();
            let mut row = json!({"class":c.name,"file":file,"line":h.line(),"score":h.score});
            if !c.base.is_empty() {
                row["base"] = json!(c.base)
            }
            if !h.relation.is_empty() {
                row["relation"] = json!(h.relation)
            }
            let key = h.name().to_ascii_lowercase();
            if let Some(m) = h.method {
                row["method"] = json!(m.name);
                row["signature"] = json!(m.signature);
                if !sent.contains(&key) {
                    let refs = self.samples(&key, q);
                    if !refs.is_empty() {
                        row["references"] = Value::Array(refs)
                    }
                }
            }
            let live = cache.entry(file).or_insert_with(|| {
                let source = Live::load(self.source_for(file)?, q.adaptive)?;
                retained += source.text.len();
                Some(source)
            });
            let excerpt = live.as_ref().and_then(|x| x.excerpt(h, self.region(h), q));
            if retained > MAX_FILE as usize {
                if let Some(Some(evicted)) = cache.remove(file) {
                    retained -= evicted.text.len()
                }
            }
            let mut included = vec![];
            if let Some(lines) = excerpt {
                let mut source = vec![];
                for (n, line) in lines {
                    if covered.contains(&(file, n)) {
                        continue;
                    }
                    if q.adaptive
                        && line
                            .split_once(':')
                            .is_some_and(|(_, s)| s.trim().is_empty())
                    {
                        continue;
                    }
                    included.push(n);
                    source.push(Value::String(line));
                }
                if !source.is_empty() {
                    row["source"] = Value::Array(source)
                }
            } else {
                row["source_unavailable"] = json!(true)
            }
            let base = used + usize::from(!rows.is_empty());
            if base + go_size(&row) > q.budget {
                row.as_object_mut().unwrap().remove("references");
                row["context_omitted_for_budget"] = json!(true);
            }
            while !included.is_empty() && base + go_size(&row) > q.budget {
                // Signed differences matter when the declaration line was already sent.
                let pos = if 2 * h.line() > included[0] + included.last().unwrap() {
                    0
                } else {
                    included.len() - 1
                };
                included.remove(pos);
                row["source"].as_array_mut().unwrap().remove(pos);
                if included.is_empty() {
                    row.as_object_mut().unwrap().remove("source");
                }
            }
            let next = base + go_size(&row);
            if next > q.budget {
                break;
            }
            used = next;
            if row.get("references").is_some() {
                sent.insert(key);
            }
            covered.extend(included.into_iter().map(|n| (file, n)));
            rows.push(row);
        }
        out["truncated"] = json!(total > rows.len());
        out["results"] = Value::Array(rows);
        if go_size(&out) > q.budget {
            return Err("query metadata exceeds budget_bytes");
        }
        Ok(out)
    }
}

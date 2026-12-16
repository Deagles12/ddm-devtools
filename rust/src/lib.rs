//! Read-only Enforce declaration snapshots for MCP and embedded consumers.
pub mod audits;
mod callsite;
mod git_tools;
mod impact;
pub mod logs;
pub mod parser;
pub mod references;
mod scan;
pub mod source;
pub mod validate;
use scan::Source;
use std::sync::Arc;
mod calls;
mod context;
pub use context::ContextQuery;
mod relations;
mod symbols;
use parser::Class;

use serde_json::{json, Value};
use std::collections::{BTreeMap, HashMap, HashSet};

const MAX_FILE: u64 = 8 << 20;
type Bucket = BTreeMap<String, Vec<(usize, usize)>>;

#[derive(Default)]
pub struct Index {
    classes: Vec<Arc<Class>>,
    files: Vec<Arc<Source>>,
    refs: HashMap<String, Entries>,
    children: HashMap<String, Vec<usize>>,
    stats: Counts,
    pages: symbols::PageCache,
    names: Lexicon,
    methods: Lexicon,
}

type Entries = Vec<(usize, usize)>;

#[derive(Default)]
struct Lexicon {
    sorted: Vec<(String, Entries)>,
    triples: HashMap<[u8; 3], Vec<usize>>,
}

impl Lexicon {
    fn build(buckets: Bucket) -> Self {
        let sorted: Vec<_> = buckets
            .into_iter()
            .map(|(name, mut ids)| {
                ids.shrink_to_fit();
                (name, ids)
            })
            .collect();
        let mut triples = HashMap::<[u8; 3], Vec<usize>>::new();
        for (i, (name, _)) in sorted.iter().enumerate() {
            for chunk in name.as_bytes().windows(3) {
                let ids = triples.entry([chunk[0], chunk[1], chunk[2]]).or_default();
                if ids.last() != Some(&i) {
                    ids.push(i)
                }
            }
        }
        Self { sorted, triples }
    }

    fn get(&self, key: &str) -> Option<&Entries> {
        self.sorted
            .binary_search_by(|(s, _)| s.as_str().cmp(key))
            .ok()
            .map(|i| &self.sorted[i].1)
    }

    fn partial(&self, q: &str, mut visit: impl FnMut(&Entries)) {
        let mut candidates: Option<&Vec<usize>> = None;
        for chunk in q.as_bytes().windows(3) {
            let Some(ids) = self.triples.get(chunk) else {
                return;
            };
            if candidates.is_none_or(|best| ids.len() < best.len()) {
                candidates = Some(ids)
            }
        }
        let mut check = |(key, bucket): &(String, Entries)| {
            if key != q && key.contains(q) {
                visit(bucket)
            }
        };
        if let Some(ids) = candidates {
            for &i in ids {
                check(&self.sorted[i])
            }
        } else {
            self.sorted.iter().for_each(check);
        }
    }
}

#[derive(Default)]
pub struct Counts {
    pub classes: usize,
    pub methods: usize,
    pub files: usize,
    pub hits: usize,
    pub parsed: usize,
    pub refs: usize,
    pub truncated: usize,
    pub skipped: usize,
    pub problems: Vec<String>,
}

impl Index {
    pub fn counts(&self) -> &Counts {
        &self.stats
    }
    pub fn find_references(&self, q: &str, limit: i64) -> Result<Value, &'static str> {
        self.scoped_references(q, limit, None)
    }
    pub fn scoped_references(
        &self,
        q: &str,
        limit: i64,
        scope: Option<&std::path::Path>,
    ) -> Result<Value, &'static str> {
        if !references::valid_ident(q) {
            return Err("query must be a method identifier");
        }
        let limit = if limit <= 0 {
            20
        } else {
            limit.min(100) as usize
        };
        let matches = self
            .refs
            .get(&q.to_ascii_lowercase())
            .map(Vec::as_slice)
            .unwrap_or_default();
        let mut results = Vec::new();
        let mut total = 0usize;
        for &(i, j) in matches {
            if scope.is_some_and(|p| !self.files[i].path.starts_with(p)) {
                continue;
            }
            total += 1;
            if results.len() >= limit {
                continue;
            }
            let file = &self.files[i];
            let r = &file.refs[j];
            let mut value = json!({"file":file.path,"line":r.line,"kind":r.kind,"symbol":r.symbol});
            if !r.receiver.is_empty() {
                value["receiver"] = json!(r.receiver);
            }
            results.push(value);
        }
        Ok(
            json!({"query":q,"results":results,"total":total,"truncated":total>results.len(),"reference_truncated_files":self.truncated_files(scope),"note":"Lexical call/declaration candidates; receiver types and overload resolution are not inferred. Verify with read_source."}),
        )
    }

    pub fn from_classes(classes: Vec<Class>) -> Self {
        Self::from_shared(classes.into_iter().map(Arc::new).collect())
    }
    fn from_shared(mut classes: Vec<Arc<Class>>) -> Self {
        classes.sort_by(|a, b| a.file.cmp(&b.file).then(a.line.cmp(&b.line)));
        let mut children = HashMap::<String, Vec<usize>>::new();
        let mut names = Bucket::new();
        let mut methods = Bucket::new();

        for (i, c) in classes.iter().enumerate() {
            if !c.base.is_empty() {
                children
                    .entry(c.base.to_ascii_lowercase())
                    .or_default()
                    .push(i);
            }
            names
                .entry(c.name.to_ascii_lowercase())
                .or_default()
                .push((i, 0));
            for (j, m) in c.methods.iter().enumerate() {
                methods
                    .entry(m.name.to_ascii_lowercase())
                    .or_default()
                    .push((i, j));
            }
        }
        Self {
            stats: Counts {
                classes: classes.len(),
                methods: classes.iter().map(|c| c.methods.len()).sum(),
                ..Default::default()
            },
            classes,
            children,
            names: Lexicon::build(names),
            methods: Lexicon::build(methods),
            ..Default::default()
        }
    }

    fn declarations(&self, class: &str) -> &[(usize, usize)] {
        self.names
            .get(&class.to_ascii_lowercase())
            .map(Vec::as_slice)
            .unwrap_or_default()
    }

    pub fn find(
        &self,
        query: &str,
        method: bool,
        class: &str,
        exact: bool,
        limit: i64,
    ) -> Result<Value, &'static str> {
        if query.trim().is_empty() {
            return Err("query required");
        }
        let q = query.to_lowercase();
        let limit = if limit <= 0 {
            20
        } else {
            limit.min(100) as usize
        };
        let map = if method { &self.methods } else { &self.names };
        let mut results = Vec::new();
        let mut total = 0usize;
        let mut seen = HashSet::new();
        let mut visit = |bucket: &Vec<(usize, usize)>| {
            for &(i, j) in bucket {
                let c = &self.classes[i];
                if method && !class.is_empty() && !class.eq_ignore_ascii_case(&c.name) {
                    continue;
                }
                if method {
                    let m = &c.methods[j];
                    if !seen.insert((&c.file, m.line, &m.signature)) {
                        continue;
                    }
                }
                total += 1;
                if results.len() >= limit {
                    continue;
                }
                results.push(if method{
                    json!({"class":c.name,"method":c.methods[j],"file":c.file,"module":c.module,"modded":c.modded})
                }else{
                    json!({"name":c.name,"base":c.base,"file":c.file,"module":c.module,"modded":c.modded,"line":c.line,"method_count":c.methods.len()})
                });
            }
        };
        if let Some(bucket) = map.get(&q) {
            visit(bucket)
        }
        if !exact {
            map.partial(&q, visit);
        }
        Ok(
            json!({"results":results,"total":total,"truncated":total>results.len(),"note":"Heuristic source index, not compiler; modded declarations kept separately"}),
        )
    }
}

#[test]
fn order_and_overloads() {
    let idx = Index::from_classes(parser::parse(
        "class AProbe {} class Probe { void M(); void M(); void M(int x); } modded class Probe {}",
        "a.c",
        "root",
    ));
    let r = idx.find("probe", false, "", false, 1).unwrap();
    assert_eq!(r["total"], 3);
    assert_eq!(r["results"][0]["name"], "Probe");
    assert_eq!(idx.find("m", true, "probe", true, 20).unwrap()["total"], 2);
}

fn trim_rows(mut out: Value, keys: &[&str]) -> Result<Value, String> {
    while symbols::go_size(&out) > 28000 {
        let Some(key) = keys
            .iter()
            .copied()
            .find(|k| out[*k].as_array().is_some_and(|v| !v.is_empty()))
        else {
            return Err("response metadata exceeds size limit".into());
        };
        out[key].as_array_mut().unwrap().pop();
        out[format!("{key}_truncated")] = Value::Bool(true);
    }
    Ok(out)
}

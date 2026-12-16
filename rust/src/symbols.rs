use crate::{references::valid_ident, Index};
use serde_json::{json, Value};

// A snapshot owns its cache. Publishing a new index invalidates all pages.
type PageKey = (String, String, i64, i64, i64);
#[derive(Default)]
pub(super) struct PageCache(std::sync::Mutex<std::collections::VecDeque<(PageKey, Value)>>);

impl PageCache {
    fn get(&self, key: &PageKey) -> Option<Value> {
        self.0
            .lock()
            .unwrap()
            .iter()
            .find(|(k, _)| k == key)
            .map(|(_, v)| v.clone())
    }
    fn put(&self, key: PageKey, value: &Value) {
        let mut pages = self.0.lock().unwrap();
        if pages.len() >= 32 {
            pages.pop_front();
        }
        pages.push_back((key, value.clone()));
    }
}

// Banded byte Levenshtein. Query validation bounds candidate length at 130.
fn fuzzy(a: &[u8], b: &[u8]) -> Option<usize> {
    let cap = if a.len() >= 8 { 2 } else { 1 };
    if a.len() < 4 || a.len().abs_diff(b.len()) > cap {
        return None;
    }
    let mut prev = [cap + 1; 131];
    let mut next = prev;
    for (j, v) in prev.iter_mut().enumerate().take(cap + 1) {
        *v = j;
    }
    for i in 1..=a.len() {
        let lo = i.saturating_sub(cap).max(1);
        let hi = (i + cap).min(b.len());
        next[lo - 1] = i.min(cap + 1);
        let mut best = next[lo - 1];
        for j in lo..=hi {
            next[j] = (prev[j] + 1)
                .min(next[j - 1] + 1)
                .min(prev[j - 1] + usize::from(a[i - 1] != b[j - 1]));
            best = best.min(next[j]);
        }
        if best > cap {
            return None;
        }
        std::mem::swap(&mut prev, &mut next);
    }
    (prev[b.len()] <= cap).then_some(prev[b.len()])
}

// Myers bit-vector distance evaluates a short pattern in one word per byte.
// Longer patterns use the bounded dynamic program above.
struct Pattern<'a> {
    q: &'a str,
    masks: [u64; 256],
}
impl<'a> Pattern<'a> {
    fn new(q: &'a str) -> Self {
        let mut masks = [0; 256];
        for (i, b) in q.bytes().take(64).enumerate() {
            masks[b as usize] |= 1u64 << i
        }
        Self { q, masks }
    }
    fn distance(&self, name: &str) -> Option<usize> {
        let n = self.q.len();
        if n > 64 {
            return fuzzy(self.q.as_bytes(), name.as_bytes());
        }
        let cap = if n >= 8 { 2 } else { 1 };
        if n < 4 || n.abs_diff(name.len()) > cap {
            return None;
        }
        let top = 1u64 << (n - 1);
        let (mut pos, mut neg, mut score) = (u64::MAX, 0u64, n);
        for c in name.bytes() {
            let eq = self.masks[c as usize];
            let vertical = eq | neg;
            let horizontal = (((eq & pos).wrapping_add(pos)) ^ pos) | eq;
            let plus = neg | !(horizontal | pos);
            let minus = pos & horizontal;
            score += usize::from(plus & top != 0);
            score -= usize::from(minus & top != 0);
            let shifted = (plus << 1) | 1;
            pos = (minus << 1) | !(vertical | shifted);
            neg = shifted & vertical;
        }
        (score <= cap).then_some(score)
    }
    fn rank(&self, name: &str) -> Option<(usize, usize)> {
        let q = self.q;
        if q == name {
            Some((0, 0))
        } else if name.starts_with(q) {
            Some((1, 0))
        } else if name.contains(q) {
            Some((2, 0))
        } else {
            self.distance(name).map(|d| (3, d))
        }
    }
}

// encoding/json escapes HTML-sensitive characters and JavaScript line separators.
pub(crate) fn go_size(value: &Value) -> usize {
    let s = value.to_string();
    s.len()
        + s.chars()
            .map(|c| match c {
                '<' | '>' | '&' => 5,
                '\u{2028}' | '\u{2029}' => 3,
                _ => 0,
            })
            .sum::<usize>()
}

impl Index {
    pub fn search_symbols(
        &self,
        query: &str,
        kind: &str,
        limit: i64,
        offset: i64,
        budget: i64,
    ) -> Result<Value, String> {
        self.scoped_symbols(query, kind, limit, offset, budget, ("", None))
    }
    pub fn scoped_symbols(
        &self,
        query: &str,
        kind: &str,
        limit: i64,
        offset: i64,
        budget: i64,
        filters: (&str, Option<&std::path::Path>),
    ) -> Result<Value, String> {
        let (class, scope) = filters;
        let cacheable = class.is_empty() && scope.is_none();
        let q = query.trim().replace('İ', "i").to_lowercase();
        if q.len() > 128 || !valid_ident(&q) {
            return Err("query must be an identifier of 1..128 bytes".into());
        }
        let kind = match kind {
            "" | "all" => "all",
            "class" | "method" => kind,
            _ => return Err("kind must be all, class or method".into()),
        };
        if !(0..=1_000_000).contains(&offset) {
            return Err("offset must be 0..1000000".into());
        }
        let page_key = (q.clone(), kind.to_owned(), limit, offset, budget);
        if cacheable {
            if let Some(cached) = self.pages.get(&page_key) {
                return Ok(cached);
            }
        }
        let offset = offset as usize;
        let n = if limit > 0 {
            limit.min(100) as usize
        } else if budget == 0 {
            6
        } else {
            20
        };
        let budget = match budget {
            0 if limit > 0 => (512 * n).clamp(3072, 12000),
            0 => 3072,
            1024..=28000 => budget as usize,
            _ => return Err("budget_bytes must be 1024..28000".into()),
        };
        let pattern = Pattern::new(&q);
        let mut keys = Vec::new();
        for (k, lex) in [("class", &self.names), ("method", &self.methods)] {
            if kind != "all" && kind != k {
                continue;
            }
            for (name, entries) in &lex.sorted {
                if let Some((r, d)) = pattern.rank(name) {
                    keys.push((r, d, name, k, entries));
                }
            }
        }
        keys.sort_unstable_by_key(|&(r, d, name, k, _)| (r, d, name, k));
        let mut out = json!({"query":q,"kind":kind,"offset":offset,"results":[],"total":0,"next_offset":null,
            "skipped_files":self.stats.skipped,"note":"Fuzzy results are spelling suggestions, not resolved APIs. Pagination is stable while the index is unchanged."});
        let mut used = go_size(&out) + 128;
        let mut total = 0;
        let mut rows = Vec::new();
        let mut full = false;
        for (r, d, name, k, entries) in keys {
            let mut last = None;
            for &(id, _) in entries {
                let c = &self.classes[id];
                if scope.is_some_and(|p| !std::path::Path::new(&c.file).starts_with(p))
                    || (!class.is_empty() && !c.name.eq_ignore_ascii_case(class))
                {
                    continue;
                }
                let location = (&c.file, c.line);
                if last == Some(location) {
                    continue;
                }
                last = Some(location);
                let mut add = |m: Option<&crate::parser::Method>| {
                    total += 1;
                    if total <= offset || full || rows.len() >= n {
                        return;
                    }
                    let mut row = json!({"name":c.name,"kind":k,"class":c.name,"file":c.file,"line":c.line,
                        "match":(["exact","prefix","substring","fuzzy"][r]),"distance":d,"modded":c.modded});
                    if let Some(m) = m {
                        row["name"] = json!(m.name);
                        row["line"] = json!(m.line);
                        row["signature"] = json!(m.signature);
                    }
                    let comma = usize::from(!rows.is_empty());
                    let mut size = go_size(&row) + comma;
                    if used + size > budget && m.is_some() {
                        row.as_object_mut().unwrap().remove("signature");
                        row["signature_omitted"] = json!(true);
                        size = go_size(&row) + comma;
                    }
                    if used + size > budget {
                        full = true;
                        return;
                    }
                    used += size;
                    rows.push(row);
                };
                if k == "class" {
                    add(None)
                } else {
                    for m in &c.methods {
                        if m.name.eq_ignore_ascii_case(name) {
                            add(Some(m))
                        }
                    }
                }
            }
        }
        if offset + rows.len() < total {
            if rows.is_empty() {
                return Err("next result cannot fit budget_bytes; increase budget".into());
            }
            out["next_offset"] = json!(offset + rows.len());
        }
        out["results"] = Value::Array(rows);
        out["total"] = json!(total);
        if go_size(&out) > budget {
            return Err("search metadata exceeds budget_bytes".into());
        }
        if cacheable {
            self.pages.put(page_key, &out);
        }
        Ok(out)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    fn rank(q: &str, name: &str) -> Option<(usize, usize)> {
        Pattern::new(q).rank(name)
    }
    #[test]
    fn bit_vector_matches_banded_distance() {
        for len in 4..=64 {
            let q = "abcd".repeat(16);
            let q = &q[..len];
            let pat = Pattern::new(q);
            for i in 0..len {
                for extra in ["", "x", "xy"] {
                    let s = format!("{}{}{}", &q[..i], extra, &q[i + 1..]);
                    assert_eq!(pat.distance(&s), fuzzy(q.as_bytes(), s.as_bytes()));
                }
            }
        }
    }
    use crate::parser::parse;

    #[test]
    fn rank_and_page_over_overloads() {
        let idx=Index::from_classes(parse("class Test { void Test(); void Test(int a); }\nclass XTest {}\nclass TestZ {}\nclass Tent {}","x.c",""));
        let page = idx.search_symbols(" TEST ", "", 3, 0, 0).unwrap();
        assert_eq!(page["query"], "test");
        assert_eq!(page["total"], 6);
        assert_eq!(page["next_offset"], 3);
        assert_eq!(page["results"][0]["kind"], "class");
        assert_eq!(page["results"][2]["kind"], "method");
        let page = idx.search_symbols("Test", "all", 3, 3, 0).unwrap();
        assert_eq!(page["results"][0]["match"], "prefix");
        assert_eq!(page["results"][1]["match"], "substring");
        assert_eq!(page["results"][2]["match"], "fuzzy");
        assert_eq!(page["results"][2]["distance"], 1);
        assert!(page["next_offset"].is_null());
    }

    #[test]
    fn fuzzy_thresholds() {
        assert_eq!(rank("abc", "xbc"), None);
        assert_eq!(rank("abcdefg", "xbcdefz"), None);
        assert_eq!(rank("abcdefgh", "xbcdefgz"), Some((3, 2)));
        assert_eq!(rank("abcdefgh", "bcdefghi"), Some((3, 2)));
        assert_eq!(rank("abcdefgh", "xbydefgz"), None);
    }

    #[test]
    fn tight_budget_omits_signature_or_rejects_row() {
        let src = format!(
            "class X {{ void Foo(string x = \"{}\"); }}",
            "<".repeat(300)
        );
        let idx = Index::from_classes(parse(&src, "x.c", ""));
        let page = idx.search_symbols("foo", "method", 1, 0, 1024).unwrap();
        assert_eq!(page["results"][0]["signature_omitted"], true);
        let idx = Index::from_classes(parse(&src, &"a".repeat(1024), ""));
        assert_eq!(
            idx.search_symbols("foo", "method", 1, 0, 1024).unwrap_err(),
            "next result cannot fit budget_bytes; increase budget"
        );
    }
}

use crate::Index;
use serde_json::{json, Value};
use std::collections::{HashSet, VecDeque};

fn result_limit(n: i64) -> usize {
    if n <= 0 {
        20
    } else {
        n.min(100) as usize
    }
}

impl Index {
    pub fn dependencies(&self, class: &str, limit: i64) -> Result<Value, &'static str> {
        if class.trim().is_empty() {
            return Err("class required");
        }
        let n = result_limit(limit);
        let bases: Vec<_> = self
            .declarations(class)
            .iter()
            .take(n)
            .map(|&(i, _)| {
                let c = &self.classes[i];
                json!({"class":c.name,"file":c.file,"base":c.base,"module":c.module,
                "base_indexed":c.base.is_empty() || !self.declarations(&c.base).is_empty()})
            })
            .collect();
        let mut children: Vec<_> = self
            .children
            .get(&class.to_ascii_lowercase())
            .into_iter()
            .flatten()
            .map(|&i| &self.classes[i])
            .collect();
        children.sort_by_cached_key(|c| format!("{}{}{}", c.name, c.file, c.line));
        let rows: Vec<_> = children
            .iter()
            .take(n)
            .map(|c| json!({"class":c.name,"file":c.file,"module":c.module,"line":c.line}))
            .collect();
        Ok(
            json!({"declarations":bases,"direct_children":rows,"total_children":children.len(),
            "note":"Explicit inheritance only; does not resolve modded load order or native API."}),
        )
    }

    pub fn describe(&self, class: &str, limit: i64) -> Result<Value, &'static str> {
        if class.is_empty() {
            return Err("class required");
        }
        let limit = result_limit(limit);
        let defs = self.declarations(class);
        let declarations: Vec<_> = defs
            .iter()
            .take(limit)
            .map(|&(i, _)| {
                let c = &self.classes[i];
                // An empty method list is a nil slice in the Go response.
                let methods =
                    (!c.methods.is_empty()).then_some(&c.methods[..limit.min(c.methods.len())]);
                json!({"name":c.name,"base":c.base,"modded":c.modded,"file":c.file,"line":c.line,
                "module":c.module,"methods":methods,"method_count":c.methods.len()})
            })
            .collect();
        Ok(
            json!({"declarations":declarations,"total":defs.len(),"note":"Methods limited per declaration; use find_method or read_source for details"}),
        )
    }

    // Visit each name once, retaining all its declarations in source order.
    fn ancestors<'a>(
        &'a self,
        class: &'a str,
    ) -> impl Iterator<Item = (&'a str, &'a [(usize, usize)])> + 'a {
        let mut queue = VecDeque::from([class]);
        let mut seen = HashSet::new();
        std::iter::from_fn(move || {
            while let Some(name) = queue.pop_front() {
                if !seen.insert(name.to_lowercase()) {
                    continue;
                }
                let defs = self.declarations(name);
                for &(i, _) in defs {
                    let base = &self.classes[i].base;
                    if !base.is_empty() {
                        queue.push_back(base.as_str());
                    }
                }
                return Some((name, defs));
            }
            None
        })
    }

    pub fn inheritance(&self, class: &str, limit: i64) -> Result<Value, &'static str> {
        if class.is_empty() {
            return Err("class required");
        }
        let limit = result_limit(limit);
        let mut nodes = Vec::new();
        for (name, defs) in self.ancestors(class) {
            if defs.is_empty() {
                nodes.push(json!({"class":name,"unresolved":true}));
            }
            for &(i, _) in defs.iter().take(limit - nodes.len()) {
                let c = &self.classes[i];
                nodes.push(json!({"class":c.name,"base":c.base,"modded":c.modded,"file":c.file,"line":c.line}));
            }
            if nodes.len() == limit {
                break;
            }
        }
        Ok(
            json!({"nodes":nodes,"note":"Explicit base declarations only; actual modded order depends on load order; unresolved is not necessarily an error"}),
        )
    }

    pub fn check_method(&self, class: &str, query: &str) -> Result<Value, &'static str> {
        if class.is_empty() || query.is_empty() {
            return Err("class and query required");
        }
        let mut hits = Vec::new();
        let mut unresolved = Vec::new();
        // Go EqualFold also folds the Kelvin sign and long s into ASCII.
        let query = query.replace('K', "K").replace('ſ', "s");
        for (name, defs) in self.ancestors(class).take(100) {
            if defs.is_empty() {
                unresolved.push(name);
            }
            for &(i, _) in defs {
                let c = &self.classes[i];
                for method in c
                    .methods
                    .iter()
                    .filter(|m| m.name.eq_ignore_ascii_case(&query))
                    .take(100 - hits.len())
                {
                    hits.push(json!({"class":c.name,"file":c.file,"method":method}));
                }
            }
        }
        Ok(
            json!({"found":!hits.is_empty(),"matches":hits,"unresolved_bases":unresolved,"note":"Not found means not indexed, not necessarily invalid. Native API, overload resolution and mod load order need compiler/runtime verification."}),
        )
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::parser::parse;

    fn sample() -> Index {
        Index::from_classes(parse(
            "class A:B {void F();void G();}\nmodded class A:Missing {}\nclass B:a {void F();}",
            "a.c",
            "r",
        ))
    }

    #[test]
    fn describe_limits_both_levels() {
        let index = sample();
        let d = index.describe("a", 1).unwrap();
        assert_eq!(d["total"], 2);
        assert_eq!(d["declarations"].as_array().unwrap().len(), 1);
        assert_eq!(d["declarations"][0]["method_count"], 2);
        assert_eq!(d["declarations"][0]["methods"].as_array().unwrap().len(), 1);
        assert_eq!(
            index.describe("A", 0).unwrap()["declarations"][1]["methods"],
            Value::Null
        );
        assert_eq!(index.describe("", 0), Err("class required"));
    }

    #[test]
    fn inheritance_handles_cycles_and_missing_bases() {
        let index = sample();
        let nodes = &index.inheritance("a", 0).unwrap()["nodes"];
        assert_eq!(nodes.as_array().unwrap().len(), 4);
        assert_eq!(nodes[1]["modded"], true);
        assert_eq!(nodes[2]["class"], "B");
        assert_eq!(nodes[3], json!({"class":"Missing","unresolved":true}));
        assert_eq!(
            index.inheritance("A", 1).unwrap()["nodes"]
                .as_array()
                .unwrap()
                .len(),
            1
        );
        assert_eq!(index.inheritance("", 1), Err("class required"));
    }

    #[test]
    fn check_method_preserves_direct_and_inherited_matches() {
        let index = sample();
        let d = index.check_method("a", "f").unwrap();
        assert_eq!(d["found"], true);
        assert_eq!(d["matches"].as_array().unwrap().len(), 2);
        assert_eq!(d["matches"][1]["class"], "B");
        assert_eq!(d["unresolved_bases"], json!(["Missing"]));
        assert_eq!(index.check_method("A", "Nope").unwrap()["found"], false);
        assert_eq!(index.check_method("A", ""), Err("class and query required"));
    }
}

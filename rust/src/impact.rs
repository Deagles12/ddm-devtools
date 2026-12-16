use crate::{references::valid_ident, trim_rows, Index};
use serde_json::{json, Value};
use std::{collections::HashSet, path::Path};

impl Index {
    pub(crate) fn truncated_files(&self, scope: Option<&Path>) -> usize {
        scope.map_or(self.stats.truncated, |root| {
            self.files
                .iter()
                .filter(|f| f.truncated && f.path.starts_with(root))
                .count()
        })
    }

    /// Traverse the whole inheritance graph before filtering returned evidence.
    pub fn impact_analysis(
        &self,
        class: &str,
        method: &str,
        scope: Option<&Path>,
        limit: i64,
    ) -> Result<Value, String> {
        if !valid_ident(class) || class.len() > 256 {
            return Err("class must be an identifier".into());
        }
        if !method.is_empty() && (!valid_ident(method) || method.len() > 256) {
            return Err("query must be a method identifier".into());
        }
        let n = if limit <= 0 {
            20
        } else {
            limit.min(40) as usize
        };
        let target = class.to_ascii_lowercase();
        let mut seen = HashSet::from([target.clone()]);
        let mut queue = vec![(target, 0usize)];
        let mut graph_limited = false;
        let mut cursor = 0;
        while cursor < queue.len() {
            let (key, depth) = &queue[cursor];
            let depth = *depth + 1;
            let mut children: Vec<_> = self
                .children
                .get(key)
                .into_iter()
                .flatten()
                .map(|&i| self.classes[i].name.to_ascii_lowercase())
                .collect();
            children.sort_unstable();
            for child in children {
                if seen.contains(&child) {
                    continue;
                }
                if queue.len() >= 256 {
                    graph_limited = true;
                    continue;
                }
                seen.insert(child.clone());
                queue.push((child, depth));
            }
            cursor += 1;
        }
        let mut declarations = vec![];
        let mut methods = vec![];
        let mut refs = vec![];
        let (mut dc, mut mc, mut rc) = (0, 0, 0);
        for (key, depth) in &queue {
            for &(i, _) in self.declarations(key) {
                let c = &self.classes[i];
                if scope.is_some_and(|root| !Path::new(&c.file).starts_with(root)) {
                    continue;
                }
                dc += 1;
                if dc <= n {
                    declarations.push(json!({"class":c.name,"base":c.base,"modded":c.modded,"file":c.file,"line":c.line,"depth":depth}))
                }
                if method.is_empty() {
                    continue;
                }
                for m in c.methods.iter().filter(|m| m.name == method) {
                    mc += 1;
                    if mc <= n {
                        methods.push(json!({"class":c.name,"file":c.file,"line":m.line,"signature":m.signature,"depth":depth}))
                    }
                }
            }
        }
        for &(i, j) in self
            .refs
            .get(&method.to_ascii_lowercase())
            .into_iter()
            .flatten()
        {
            let f = &self.files[i];
            let r = &f.refs[j];
            if r.symbol != method || scope.is_some_and(|root| !f.path.starts_with(root)) {
                continue;
            }
            rc += 1;
            if rc <= n {
                refs.push(json!({"file":f.path,"line":r.line,"receiver":r.receiver,"kind":r.kind}))
            }
        }
        trim_rows(
            json!({
                "class":class,"method":method,"class_indexed":!self.declarations(class).is_empty(),
                "descendant_names":queue.len()-1,"graph_truncated":graph_limited,
                "declarations":declarations,"declarations_total":dc,"declarations_truncated":dc>n,
                "method_declarations":methods,"method_declarations_total":mc,"method_declarations_truncated":mc>n,
                "reference_candidates":refs,"reference_candidates_total":rc,"reference_candidates_truncated":rc>n,
                "skipped_files":self.stats.skipped,"reference_truncated_files":self.truncated_files(scope),
                "note":"Explicit inheritance only. Method-name references are lexical candidates, not resolved callers; unrelated classes may match. Scope filters returned evidence, not graph traversal."
            }),
            &[
                "reference_candidates",
                "method_declarations",
                "declarations",
            ],
        )
    }
}

#[test]
fn scoped_cycle() {
    let mut classes = crate::parser::parse("class A:B {}", "a.c", "");
    classes.extend(crate::parser::parse("class B:A {void Run();}", "b.c", ""));
    let idx = Index::from_classes(classes);
    let r = idx
        .impact_analysis("a", "Run", Some(Path::new("b.c")), 1)
        .unwrap();
    assert_eq!(r["descendant_names"], 1);
    assert_eq!(r["declarations_total"], 1);
    assert_eq!(r["method_declarations"][0]["depth"], 1);
}

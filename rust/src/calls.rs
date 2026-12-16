use crate::{
    parser::{ident, lex, matching, Class, Method, Token},
    Index,
};
use serde_json::{json, Value};
use std::collections::{HashSet, VecDeque};

fn identifier(s: &[u8]) -> bool {
    !s.is_empty() && !s[0].is_ascii_digit() && s.iter().copied().all(ident)
}

pub(crate) fn method_shape(signature: &str) -> Option<(usize, Vec<String>)> {
    shape_tokens(&lex(signature.as_bytes()))
}

pub(crate) fn shape_tokens(tokens: &[Token]) -> Option<(usize, Vec<String>)> {
    let open = tokens.iter().position(|t| t.text == b"(")?;
    let end = matching(tokens, open, b")")?;
    if end + 1 != tokens.len() {
        return None;
    }
    let mut start = open + 1;
    let mut types = Vec::new();
    let mut required = 0;
    if start == end {
        return Some((required, types));
    }
    let mut depth = [0i32; 4];
    let mut default = None;
    // Treat the closing parenthesis as the final parameter separator.
    for (i, t) in tokens.iter().enumerate().skip(start) {
        if i == end || (t.text == b"," && depth == [0; 4]) {
            let cut = default.unwrap_or(i);
            if depth != [0; 4] || cut < start + 2 || !identifier(tokens[cut - 1].text) {
                return None;
            }
            if default.is_none() {
                if required != types.len() {
                    return None;
                }
                required += 1;
            }
            let bytes = tokens[start..cut - 1]
                .iter()
                .flat_map(|x| x.text.iter().copied())
                .collect();
            types.push(String::from_utf8(bytes).ok()?);
            start = i + 1;
            default = None;
            continue;
        }
        match t.text {
            b"=" if depth == [0; 4] && default.is_none() => default = Some(i),
            b"<" if default.is_none() => depth[0] += 1,
            b">" if default.is_none() => depth[0] -= 1,
            b"(" => depth[1] += 1,
            b")" => depth[1] -= 1,
            b"[" => depth[2] += 1,
            b"]" => depth[2] -= 1,
            b"{" => depth[3] += 1,
            b"}" => depth[3] -= 1,
            _ => {}
        }
        if depth.iter().any(|&d| d < 0) {
            return None;
        }
    }
    Some((required, types))
}

impl Index {
    pub(crate) fn candidates(
        &self,
        seeds: &[&str],
        query: &str,
        exclude: Option<&Class>,
    ) -> (Vec<(&Class, &Method)>, bool) {
        let mut queue = VecDeque::from(seeds.to_vec());
        let mut seen = HashSet::new();
        let mut incomplete = false;
        let mut candidates = Vec::new();
        'walk: while let Some(name) = queue.pop_front() {
            if name.is_empty() || !seen.insert(name.to_ascii_lowercase()) {
                continue;
            }
            if seen.len() > 128 {
                incomplete = true;
                break;
            }
            let defs = self.declarations(name);
            incomplete |= defs.is_empty();
            for &(id, _) in defs {
                let c = self.classes[id].as_ref();
                if !c.base.is_empty() {
                    queue.push_back(&c.base);
                }
                if exclude.is_some_and(|e| e.file == c.file && e.line == c.line && e.name == c.name)
                {
                    continue;
                }
                for m in c.methods.iter().filter(|m| m.name == query) {
                    if candidates.len() == 100 {
                        incomplete = true;
                        break 'walk;
                    }
                    candidates.push((c, m));
                }
            }
        }
        (candidates, incomplete)
    }

    pub fn check_call(
        &self,
        class: &str,
        query: &str,
        mut argc: Option<i64>,
        mut types: Option<Vec<String>>,
        limit: i64,
    ) -> Result<Value, String> {
        if !identifier(class.as_bytes()) || !identifier(query.as_bytes()) {
            return Err("class and query must be identifiers".into());
        }
        if let Some(args) = &mut types {
            if argc.is_some_and(|n| n != args.len() as i64) {
                return Err("argc conflicts with argument_types".into());
            }
            argc = Some(args.len() as i64);
            for arg in args {
                arg.retain(|c| !c.is_whitespace());
            }
        }
        if argc.is_some_and(|n| !(0..=128).contains(&n)) {
            return Err("argc must be 0..128".into());
        }
        let limit = if limit <= 0 {
            20
        } else {
            limit.min(100) as usize
        };
        let (candidates, incomplete) = self.candidates(&[class], query, None);
        let total = candidates.len();
        let (mut arity, mut exact, mut unknown) = (0, 0, 0);
        let mut results = Vec::new();
        for (c, m) in candidates {
            let shape = method_shape(&m.signature);
            let mut row =
                json!({"class":c.name,"file":c.file,"method":m,"shape_known":shape.is_some()});
            if let Some((required, params)) = shape {
                row["required_arguments"] = json!(required);
                row["max_arguments"] = json!(params.len());
                if let Some(n) = argc.map(|n| n as usize) {
                    let compatible = (required..=params.len()).contains(&n);
                    row["arity_compatible"] = json!(compatible);
                    if compatible {
                        arity += 1;
                        if let Some(args) = &types {
                            let same = args[..] == params[..n];
                            row["exact_type_spelling_match"] = json!(same);
                            if same {
                                exact += 1;
                            }
                        }
                    }
                }
                row["parameter_types"] = json!(params);
            } else {
                unknown += 1;
            }
            if results.len() < limit {
                results.push(row);
            }
        }
        let status = if total == 0 {
            "not_indexed"
        } else if argc.is_some() && arity == 0 {
            "no_known_arity_match"
        } else if types.is_some() && exact == 0 {
            "no_exact_type_spelling_match"
        } else {
            "indexed_candidates"
        };
        Ok(
            json!({"status":status,"total_candidates":total,"arity_matches":arity,"exact_type_matches":exact,"unknown_shapes":unknown,"incomplete_hierarchy":incomplete,"results":results,"truncated":results.len()<total,"note":"Advisory only. Exact type spelling is not assignability. Native APIs, implicit conversions, macros, visibility and mod load order require the real Enforce compiler."}),
        )
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn shapes() {
        assert_eq!(
            method_shape("override void F(map<int, string> x, bool y = Test(1,2) < 3)"),
            Some((1, vec!["map<int,string>".into(), "bool".into()]))
        );
        assert_eq!(method_shape("void F(int x=1, int y)"), None);
        assert_eq!(method_shape("void F()"), Some((0, vec![])));
    }
    #[test]
    fn inherited_matches() {
        let idx = Index::from_classes(crate::parser::parse(
            "class Parent : Missing { void F(int x, int y=1); } class Child : Parent { void F(); }",
            "a.c",
            "root",
        ));
        let r = idx
            .check_call("child", "F", None, Some(vec![" int ".into()]), 1)
            .unwrap();
        assert_eq!(r["total_candidates"], 2);
        assert_eq!(r["exact_type_matches"], 1);
        assert_eq!(r["results"][0]["class"], "Child");
        assert_eq!(r["truncated"], true);
        assert_eq!(r["incomplete_hierarchy"], true);
        assert_eq!(
            idx.check_call("Child", "f", None, None, 0).unwrap()["status"],
            "not_indexed"
        );
        assert!(idx
            .check_call("Child", "F", Some(1), Some(vec![]), 0)
            .is_err());
    }
}

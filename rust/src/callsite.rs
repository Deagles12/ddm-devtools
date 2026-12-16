use crate::{
    calls::method_shape,
    parser::{balanced, lex_checked, matching, Token},
    references::valid_ident,
    source::read_text,
    symbols::go_size,
    Index,
};
use serde_json::{json, Value};
use std::{collections::HashMap, path::Path};

fn name(bytes: &[u8]) -> Option<&str> {
    std::str::from_utf8(bytes).ok().filter(|s| valid_ident(s))
}

struct Body<'a> {
    class: &'a str,
    base: &'a str,
    method: &'a str,
    modded: bool,
    members: &'a [Token<'a>],
    params: &'a [Token<'a>],
    body: &'a [Token<'a>],
}

// Only ordinary class methods whose body spans the requested line.
fn bodies<'a>(t: &'a [Token<'a>], line: usize) -> Vec<Body<'a>> {
    let mut out = Vec::new();
    for (i, pair) in t.windows(2).enumerate() {
        if pair[0].text != b"class" {
            continue;
        }
        let Some(class) = name(pair[1].text) else {
            continue;
        };
        let mut j = i + 2;
        let mut base = "";
        if j + 1 < t.len() && matches!(t[j].text, b":" | b"extends") {
            base = std::str::from_utf8(t[j + 1].text).unwrap_or("�");
            j += 2;
        }
        while j < t.len() && j - i < 64 && !matches!(t[j].text, b"{" | b";") {
            j += 1;
        }
        if j >= t.len() || t[j].text != b"{" || t[j].line > line {
            continue;
        }
        let Some(k) = matching(t, j, b"}") else {
            continue;
        };
        if t[k].line < line {
            continue;
        }
        let mut seg = j + 1;
        let mut p = seg;
        while p < k {
            match t[p].text {
                b";" => seg = p + 1,
                b"{" => {
                    let Some(end) = matching(t, p, b"}") else {
                        break;
                    };
                    p = end;
                    seg = p + 1;
                }
                b"(" => {
                    let Some(end) = matching(t, p, b")") else {
                        break;
                    };
                    if end + 1 < k && t[end + 1].text == b"{" && p > seg {
                        if let Some(method) = name(t[p - 1].text) {
                            let Some(last) = matching(t, end + 1, b"}") else {
                                break;
                            };
                            if t[end + 1].line <= line
                                && line <= t[last].line
                                && !t[seg..p]
                                    .iter()
                                    .any(|x| matches!(x.text, b"=" | b"#" | b"class"))
                            {
                                out.push(Body {
                                    class,
                                    base,
                                    method,
                                    modded: i > 0 && t[i - 1].text == b"modded",
                                    members: &t[j + 1..k],
                                    params: &t[p + 1..end],
                                    body: &t[end + 1..last],
                                });
                            }
                            p = last + 1;
                            seg = p;
                            continue;
                        }
                    }
                    p = end;
                }
                _ => {}
            }
            p += 1;
        }
    }
    out
}

#[derive(Clone, Copy)]
struct Binding<'a> {
    typ: &'a str,
    origin: &'static str,
}
type Scope<'a> = HashMap<&'a str, Binding<'a>>;

fn declaration<'a>(mut t: &[Token<'a>], origin: &'static str) -> Option<(&'a str, Binding<'a>)> {
    while t.first().is_some_and(|x| {
        matches!(
            x.text,
            b"ref"
                | b"autoptr"
                | b"out"
                | b"inout"
                | b"const"
                | b"notnull"
                | b"private"
                | b"protected"
                | b"public"
                | b"static"
        )
    }) {
        t = &t[1..];
    }
    let mut typ = name(t.first()?.text)?;
    if matches!(
        typ,
        "return"
            | "throw"
            | "break"
            | "continue"
            | "delete"
            | "new"
            | "case"
            | "else"
            | "if"
            | "while"
            | "for"
            | "foreach"
            | "switch"
            | "do"
            | "default"
            | "void"
    ) {
        return None;
    }
    let mut i = 1;
    if t.get(i)?.text == b"<" {
        i = matching(t, i, b">")? + 1;
        typ = "";
    }
    let var = name(t.get(i)?.text)?;
    let next = t.get(i + 1).map(|x| x.text);
    if !matches!(next, None | Some(b"=" | b";" | b"," | b"[")) {
        return None;
    }
    // An unknown binding still shadows outer declarations.
    if matches!(typ, "auto" | "var") || next == Some(b"[") {
        typ = ""
    }
    Some((var, Binding { typ, origin }))
}

fn parameters<'a>(t: &[Token<'a>]) -> Scope<'a> {
    let mut depth = 0usize;
    t.split(|x| match x.text {
        b"<" | b"(" | b"[" | b"{" => {
            depth += 1;
            false
        }
        b">" | b")" | b"]" | b"}" => {
            depth = depth.saturating_sub(1);
            false
        }
        b"," => depth == 0,
        _ => false,
    })
    .filter_map(|part| declaration(part, "parameter"))
    .collect()
}

fn fields<'a>(t: &[Token<'a>]) -> Scope<'a> {
    let mut vars = Scope::new();
    let mut start = 0;
    let mut i = 0;
    while i < t.len() {
        match t[i].text {
            b"{" => {
                let Some(end) = matching(t, i, b"}") else {
                    break;
                };
                i = end;
                start = i + 1;
            }
            b";" => {
                let part = &t[start..i];
                start = i + 1;
                if let Some((var, mut binding)) = declaration(part, "declared_field") {
                    let mut depth = 0;
                    let unsupported = part.iter().any(|x| match x.text {
                        b"<" | b"(" | b"[" => {
                            depth += 1;
                            false
                        }
                        b">" | b")" | b"]" => {
                            depth -= 1;
                            false
                        }
                        b"#" => true,
                        b"," => depth == 0,
                        _ => false,
                    });
                    if !unsupported {
                        if vars.contains_key(var) {
                            binding.typ = ""
                        }
                        vars.insert(var, binding);
                    }
                }
            }
            _ => {}
        }
        i += 1;
    }
    vars
}

fn arity(t: &[Token], open: usize) -> Option<usize> {
    let end = matching(t, open, b")")?;
    if end == open + 1 {
        return Some(0);
    }
    let mut depth = 0usize;
    let mut n = 1;
    for x in &t[open + 1..end] {
        match x.text {
            b"(" | b"[" | b"{" => depth += 1,
            b")" | b"]" | b"}" => depth = depth.checked_sub(1)?,
            b"," if depth == 0 => n += 1,
            b"<" | b">" => return None,
            _ => {}
        }
    }
    (depth == 0).then_some(n)
}

fn receiver<'a>(
    b: &Body<'a>,
    i: usize,
    scopes: &[Scope<'a>],
    fields: &Scope<'a>,
) -> (&'a str, Binding<'a>) {
    let t = b.body;
    let unknown = Binding {
        typ: "",
        origin: "unknown",
    };
    if i >= 2 && t[i - 1].text == b"." {
        let Some(var) = name(t[i - 2].text) else {
            return ("", unknown);
        };
        let binding = if i >= 3 && matches!(t[i - 3].text, b"." | b":") {
            if i >= 4
                && t[i - 3].text == b"."
                && t[i - 4].text == b"this"
                && (i < 5 || !matches!(t[i - 5].text, b"." | b":"))
            {
                fields
                    .get(var)
                    .map(|v| Binding {
                        typ: v.typ,
                        origin: "explicit_this_field",
                    })
                    .unwrap_or(unknown)
            } else {
                unknown
            }
        } else {
            match var {
                "this" => Binding {
                    typ: b.class,
                    origin: "this",
                },
                "super" if !b.modded && !b.base.is_empty() => Binding {
                    typ: b.base,
                    origin: "explicit_base",
                },
                "super" => Binding {
                    typ: "",
                    origin: "modded_or_unknown_base",
                },
                _ => scopes
                    .iter()
                    .rev()
                    .find_map(|s| s.get(var))
                    .or_else(|| fields.get(var))
                    .copied()
                    .unwrap_or(unknown),
            }
        };
        (var, binding)
    } else if !matches!(t[i - 1].text, b"." | b":" | b"new") {
        (
            "",
            Binding {
                typ: b.class,
                origin: "implicit_this_candidate",
            },
        )
    } else {
        ("", unknown)
    }
}

impl Index {
    fn scan_body(&self, b: Body, line: usize, query: &str, limit: usize, rows: &mut Vec<Value>) {
        let fields = fields(b.members);
        let mut scopes = vec![parameters(b.params), Scope::new()];
        let t = b.body;
        let mut paren = 0usize;
        for i in 1..t.len() {
            if t[i].line > line {
                break;
            }
            match t[i].text {
                b"(" => paren += 1,
                b")" => paren = paren.saturating_sub(1),
                b"{" => scopes.push(Scope::new()),
                b"}" if scopes.len() > 2 => {
                    scopes.pop();
                }
                _ => {}
            }
            if paren == 0 && matches!(t[i - 1].text, b"{" | b";" | b"}") {
                let mut end = i;
                while end < t.len() && end - i < 64 && !matches!(t[end].text, b";" | b"{" | b"}") {
                    end += 1
                }
                if let Some((var, v)) = declaration(&t[i..end], "local") {
                    scopes.last_mut().unwrap().insert(var, v);
                }
            }
            if t[i].line != line || i + 1 >= t.len() || t[i + 1].text != b"(" {
                continue;
            }
            let Some(symbol) = name(t[i].text) else {
                continue;
            };
            if (!query.is_empty() && symbol != query)
                || matches!(
                    symbol,
                    "if" | "while"
                        | "for"
                        | "foreach"
                        | "switch"
                        | "return"
                        | "sizeof"
                        | "catch"
                        | "typename"
                        | "defined"
                )
            {
                continue;
            }
            let (var, binding) = receiver(&b, i, &scopes, &fields);
            let argc = arity(t, i + 1);
            let mut row = json!({"owner_class":b.class,"owner_method":b.method,"method":symbol,"receiver":var,
                "receiver_origin":binding.origin,"receiver_type_candidate":binding.typ,"status":"unresolved"});
            if let Some(n) = argc {
                row["argument_count_candidate"] = json!(n);
            }
            if !binding.typ.is_empty() {
                let (matches, incomplete) = self.candidates(&[binding.typ], symbol, None);
                let mut candidates = Vec::new();
                for &(c, m) in matches.iter().take(6) {
                    let mut item =
                        json!({"class":c.name,"file":c.file,"line":m.line,"signature":m.signature});
                    if let (Some(n), Some((required, types))) = (argc, method_shape(&m.signature)) {
                        item["arity_compatible"] = json!((required..=types.len()).contains(&n));
                    }
                    candidates.push(item);
                }
                row["candidates"] = Value::Array(candidates);
                row["total_candidates"] = json!(matches.len());
                row["incomplete_hierarchy"] = json!(incomplete);
                row["status"] = json!(if matches.is_empty() {
                    "no_indexed_candidate"
                } else {
                    "indexed_candidates"
                });
            }
            rows.push(row);
            if rows.len() > limit {
                break;
            }
        }
    }

    pub fn resolve_callsite(
        &self,
        path: &Path,
        line: i64,
        query: &str,
        limit: i64,
    ) -> Result<Value, String> {
        if path.as_os_str().is_empty() || !(1..=100_000_000).contains(&line) {
            return Err("path and valid from line required".into());
        }
        if !query.is_empty() && (!valid_ident(query) || query.len() > 256) {
            return Err("query must be a method identifier".into());
        }
        if !path.to_string_lossy().to_ascii_lowercase().ends_with(".c") {
            return Err("expected an Enforce .c file".into());
        }
        let source = read_text(path)?;
        let n = if limit <= 0 {
            20
        } else {
            limit.min(20) as usize
        };
        self.resolve_line(path, &source, line as usize, query, n)
    }

    fn resolve_line(
        &self,
        path: &Path,
        source: &str,
        line: usize,
        query: &str,
        n: usize,
    ) -> Result<Value, String> {
        let (tokens, error) = lex_checked(source.as_bytes());
        if error.is_some() || !balanced(&tokens) {
            return Ok(
                json!({"file":path,"line":line,"calls":[],"status":"unsupported_or_incomplete_syntax"}),
            );
        }
        let mut rows = Vec::new();
        for b in bodies(&tokens, line) {
            self.scan_body(b, line, query, n, &mut rows);
            if rows.len() > n {
                break;
            }
        }
        let truncated = rows.len() > n;
        rows.truncate(n);
        let mut out = json!({"file":path,"line":line,"calls":rows,"calls_truncated":truncated,
            "note":"Heuristic receiver candidates from this, explicit super, simple parameters, block-local declarations, direct fields and possible implicit this. Global functions, inherited fields, unsupported expressions, macros, unusual shadowing and mod load order are not fully resolved. Confirm with real compiler."});
        while go_size(&out) > 28000 {
            if out["calls"].as_array_mut().unwrap().pop().is_none() {
                return Err("response metadata exceeds size limit".into());
            }
            out["calls_truncated"] = json!(true);
        }
        Ok(out)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::parser::parse;
    fn resolve(src: &str, q: &str, n: usize) -> Value {
        Index::from_classes(parse(src, "a.c", ""))
            .resolve_line(Path::new("a.c"), src, 2, q, n)
            .unwrap()
    }

    #[test]
    fn shadowing_and_explicit_fields() {
        let src="class X { void Run(int i); } class A { private ref X x; void M(X p){\n{ auto x; x.Run(); this.x.Run(F(1,2)); } x.Run(); p.Run(a<b); obj.x.Run(); }}";
        let out = resolve(src, "Run", 20);
        let calls = &out["calls"];
        assert_eq!(calls[0]["receiver_origin"], "local");
        assert_eq!(calls[0]["status"], "unresolved");
        assert_eq!(calls[1]["receiver_origin"], "explicit_this_field");
        assert_eq!(calls[1]["candidates"][0]["arity_compatible"], true);
        assert_eq!(calls[2]["receiver_origin"], "declared_field");
        assert_eq!(calls[2]["candidates"][0]["arity_compatible"], false);
        assert_eq!(calls[3]["receiver_origin"], "parameter");
        assert!(calls[3].get("argument_count_candidate").is_none());
        assert_eq!(calls[4]["receiver_origin"], "unknown");
    }

    #[test]
    fn base_and_unqualified_calls() {
        let src = "class X {void F();} class A extends X {void M(){\nsuper.F(); F(); this.F(); }}";
        let out = resolve(src, "", 2);
        assert_eq!(out["calls_truncated"], true);
        assert_eq!(out["calls"][0]["receiver_origin"], "explicit_base");
        assert_eq!(
            out["calls"][1]["receiver_origin"],
            "implicit_this_candidate"
        );
        assert_eq!(out["calls"][1]["candidates"][0]["class"], "X");
        let modded = src.replace("class A", "modded class A");
        assert_eq!(
            resolve(&modded, "F", 1)["calls"][0]["receiver_origin"],
            "modded_or_unknown_base"
        );
        assert_eq!(resolve(src, "f", 20)["calls"], json!([]));
    }

    #[test]
    fn rejects_incomplete_sources() {
        for src in ["class A {\nvoid F(){G();}", "class A {\nvoid F(){G();}} /*"] {
            assert_eq!(
                resolve(src, "", 20)["status"],
                "unsupported_or_incomplete_syntax"
            );
        }
    }
}

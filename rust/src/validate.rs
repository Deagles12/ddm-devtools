use crate::{
    calls::{method_shape, shape_tokens},
    parser::{lex, lex_checked, LexError, Token},
    Index,
};
use serde::Serialize;
use serde_json::{json, Value};
use std::path::Path;

#[derive(Clone, Debug, Serialize)]
pub struct Finding {
    pub file: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub line: usize,
    pub kind: String,
    pub message: String,
}

fn is_zero(n: &usize) -> bool {
    *n == 0
}

pub(crate) fn issues(text: &str, path: &Path) -> Vec<Finding> {
    let (tokens, error) = lex_checked(text.as_bytes());
    token_issues(&tokens, error, &path.to_string_lossy())
}

pub(crate) fn token_issues(tokens: &[Token], error: Option<LexError>, file: &str) -> Vec<Finding> {
    let mut out = Vec::new();
    let mut add = |line, kind: &str, message| {
        out.push(Finding {
            file: file.into(),
            line,
            kind: kind.into(),
            message,
        })
    };
    if let Some((line, message)) = error {
        add(line, "lexical", message.into());
    }
    let mut stack = Vec::new();
    for t in tokens {
        match t.text {
            b"{" | b"[" | b"(" => stack.push((t.text[0], t.line)),
            b"}" | b"]" | b")" => {
                let close = t.text[0];
                let expected = match close {
                    b')' => b'(',
                    b']' => b'[',
                    _ => b'{',
                };
                if stack.last().is_some_and(|&(open, _)| open == expected) {
                    stack.pop();
                } else {
                    add(t.line, "delimiter", format!("Unexpected {}", close as char));
                }
            }
            _ => {}
        }
    }
    for (open, line) in stack {
        add(line, "delimiter", format!("Unclosed {}", open as char));
    }
    out
}

impl Index {
    pub fn validate_enforce(&self, scope: &Path, limit: i64) -> Result<Value, String> {
        let limit = if limit <= 0 {
            20
        } else {
            limit.min(100) as usize
        };
        let mut files: Vec<_> = self
            .files
            .iter()
            .filter(|f| f.path.starts_with(scope))
            .collect();
        files.sort_by_cached_key(|f| f.path.to_string_lossy());
        let mut findings = Vec::new();
        let mut total = 0;
        let mut checked = 0;
        for f in &files {
            total += f.issues.len();
            findings.extend(f.issues.iter().take(limit - findings.len()).cloned());
            for c in &f.classes {
                for m in &c.methods {
                    if !m.signature.contains("override") {
                        continue;
                    }
                    let tokens = lex(m.signature.as_bytes());
                    if !tokens
                        .iter()
                        .take_while(|t| t.text != b"(")
                        .any(|t| t.text == b"override")
                    {
                        continue;
                    }
                    let Some((_, types)) = shape_tokens(&tokens) else {
                        continue;
                    };
                    checked += 1;
                    let mut seeds = vec![c.base.as_str()];
                    if c.modded {
                        seeds.push(c.name.as_str());
                    }
                    let (parents, mut incomplete) = self.candidates(&seeds, &m.name, Some(c));
                    let matched =
                        parents
                            .iter()
                            .any(|(_, parent)| match method_shape(&parent.signature) {
                                Some((_, params)) => params == types,
                                None => {
                                    incomplete = true;
                                    false
                                }
                            });
                    if matched {
                        continue;
                    }
                    total += 1;
                    if findings.len() == limit {
                        continue;
                    }
                    let (kind, prefix) = if parents.is_empty() {
                        ("override_unresolved", "No indexed parent declaration for")
                    } else {
                        (
                            "override_signature_unconfirmed",
                            "No exact indexed parent parameter-type match for",
                        )
                    };
                    let suffix = if incomplete {
                        " (incomplete index or unknown signature)"
                    } else {
                        ""
                    };
                    findings.push(Finding {
                        file: c.file.clone(),
                        line: m.line,
                        kind: kind.into(),
                        message: format!("{prefix} {}.{}{suffix}", c.name, m.name),
                    });
                }
            }
        }
        Ok(
            json!({"scope":scope,"files_checked":files.len(),"overrides_checked":checked,"findings":findings,"total_findings":total,"truncated":total>findings.len(),"note":"Heuristic source diagnostics, not compiler errors. Modded load order, native declarations, macros and type assignability are not resolved."}),
        )
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn diagnostic_order() {
        let rows = issues("{\n[)\n/*", Path::new("a.c"));
        let summary: Vec<_> = rows.iter().map(|r| (r.line, r.message.as_str())).collect();
        assert_eq!(
            summary,
            [
                (3, "Unclosed block comment"),
                (2, "Unexpected )"),
                (1, "Unclosed {"),
                (2, "Unclosed [")
            ]
        );
        assert_eq!(
            issues("// }\n'abc", Path::new("b.c"))[0].message,
            "Unclosed quoted string"
        );
    }
    #[test]
    fn override_scope_and_limit() {
        let dir = std::env::temp_dir().join(format!(
            "ddm-validate-{}-{}",
            std::process::id(),
            std::time::SystemTime::now()
                .duration_since(std::time::UNIX_EPOCH)
                .unwrap()
                .as_nanos()
        ));
        std::fs::create_dir(&dir).unwrap();
        let dir = dunce::canonicalize(dir).unwrap();
        let base = dir.join("base.c");
        let child = dir.join("child.c");
        std::fs::write(&base, "class Base { void F(int i); }").unwrap();
        std::fs::write(&child,"modded class Base { override void F(int x); } class Child : Base { override void F(float x); } class Other : Missing { override void G(); } ]").unwrap();
        let idx = Index::build(std::slice::from_ref(&dir)).unwrap();
        let r = idx.validate_enforce(&child, 2).unwrap();
        let full = idx.validate_enforce(&dir, 0).unwrap();
        std::fs::remove_file(base).unwrap();
        std::fs::remove_file(child).unwrap();
        std::fs::remove_dir(dir).unwrap();
        assert_eq!(r["files_checked"], 1);
        assert_eq!(r["overrides_checked"], 3);
        assert_eq!(r["total_findings"], 3);
        assert_eq!(r["truncated"], true);
        assert_eq!(r["findings"][0]["message"], "Unexpected ]");
        assert_eq!(r["findings"][1]["kind"], "override_signature_unconfirmed");
        assert_eq!(
            full["findings"][2]["message"],
            "No indexed parent declaration for Other.G (incomplete index or unknown signature)"
        );
    }
}

use crate::parser::{ident, Class, Token};
use std::collections::HashSet;

const MAX_CALLS_PER_FILE: usize = 20_000;

#[derive(Clone, Debug)]
pub struct Reference {
    pub symbol: String,
    pub line: usize,
    pub receiver: String,
    pub kind: &'static str,
}

pub fn valid_ident(q: &str) -> bool {
    !q.is_empty() && !q.as_bytes()[0].is_ascii_digit() && q.bytes().all(ident)
}

fn identifier(bytes: &[u8]) -> Option<&str> {
    std::str::from_utf8(bytes).ok().filter(|s| valid_ident(s))
}

pub(crate) fn index_calls(tokens: &[Token], classes: &[Class]) -> (Vec<Reference>, bool) {
    let declarations: HashSet<_> = classes
        .iter()
        .flat_map(|c| &c.methods)
        .map(|m| (m.name.strip_prefix('~').unwrap_or(&m.name), m.line))
        .collect();
    let mut out = Vec::new();
    for (i, pair) in tokens.windows(2).enumerate() {
        if pair[1].text != b"(" {
            continue;
        }
        let Some(symbol) = identifier(pair[0].text) else {
            continue;
        };
        if matches!(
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
        ) {
            continue;
        }
        if out.len() == MAX_CALLS_PER_FILE {
            return (out, true);
        }
        let line = pair[0].line;
        let kind = if declarations.contains(&(symbol, line)) {
            "declaration_or_call"
        } else {
            "call_candidate"
        };
        let receiver = if i >= 2 && tokens[i - 1].text == b"." {
            identifier(tokens[i - 2].text).unwrap_or_default()
        } else {
            ""
        };
        out.push(Reference {
            symbol: symbol.into(),
            line,
            receiver: receiver.into(),
            kind,
        });
    }
    (out, false)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::parser::parse_file;

    #[test]
    fn method_identifiers() {
        assert!(valid_ident("_M2"));
        for q in ["", "2M", "m()", "a.b", "~A", "é", " a"] {
            assert!(!valid_ident(q));
        }
    }

    #[test]
    fn calls_and_declarations_keep_source_order() {
        let (_, refs, truncated) = parse_file(
            r#"class A {
            ~A() {}
            void F(){ F();
                if (obj.F()) return (Get().Run()); // Ignore()
                string s = "Skip()"; /* Hidden() */
            }
        }"#,
            "a.c",
            "r",
        );
        assert!(!truncated);
        let actual: Vec<_> = refs
            .iter()
            .map(|r| (r.symbol.as_str(), r.line, r.receiver.as_str(), r.kind))
            .collect();
        assert_eq!(
            actual,
            [
                ("A", 2, "", "declaration_or_call"),
                ("F", 3, "", "declaration_or_call"),
                ("F", 3, "", "declaration_or_call"),
                ("F", 4, "obj", "call_candidate"),
                ("Get", 4, "", "call_candidate"),
                ("Run", 4, "", "call_candidate"),
            ]
        );
    }

    #[test]
    fn truncated_only_when_another_eligible_call_exists() {
        let mut src = "F();".repeat(MAX_CALLS_PER_FILE);
        src.push_str("while(1) {}");
        assert!(!parse_file(&src, "", "").2);
        src.push_str("G();");
        let (_, refs, truncated) = parse_file(&src, "", "");
        assert!(truncated);
        assert_eq!(refs.len(), MAX_CALLS_PER_FILE);
    }
}

use serde::{Deserialize, Serialize};

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct Method {
    pub name: String,
    pub signature: String,
    pub line: usize,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct Class {
    pub name: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub base: String,
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub modded: bool,
    pub file: String,
    pub line: usize,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub module: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub methods: Vec<Method>,
    pub root: String,
}

pub(crate) struct Token<'a> {
    pub(crate) text: &'a [u8],
    pub(crate) line: usize,
}

pub(crate) fn ident(c: u8) -> bool {
    c == b'_' || c.is_ascii_alphanumeric()
}

pub(crate) fn lex(s: &[u8]) -> Vec<Token<'_>> {
    let mut out = Vec::new();
    let (mut i, mut line) = (0, 1);
    while i < s.len() {
        let (start, ln, c) = (i, line, s[i]);
        i += 1;
        match c {
            0..=32 => {
                line += usize::from(c == b'\n');
                continue;
            }
            b'/' if s.get(i) == Some(&b'/') => {
                while i < s.len() && s[i] != b'\n' {
                    i += 1;
                }
                continue;
            }
            b'/' if s.get(i) == Some(&b'*') => {
                i += 1;
                while i < s.len() {
                    if s[i..].starts_with(b"*/") {
                        i += 2;
                        break;
                    }
                    line += usize::from(s[i] == b'\n');
                    i += 1;
                }
                continue;
            }
            b'"' | b'\'' => {
                while i < s.len() {
                    let ch = s[i];
                    if ch == b'\\' && i + 1 < s.len() {
                        i += 1;
                    }
                    line += usize::from(s[i] == b'\n');
                    i += 1;
                    if ch == c {
                        break;
                    }
                }
            }
            _ if ident(c) => {
                while i < s.len() && ident(s[i]) {
                    i += 1;
                }
            }
            _ => {}
        }
        out.push(Token {
            text: &s[start..i],
            line: ln,
        });
    }
    out
}

pub(crate) fn matching(tokens: &[Token], start: usize, close: &[u8]) -> Option<usize> {
    let open = tokens[start].text;
    let mut depth = 0;
    for (i, t) in tokens.iter().enumerate().skip(start) {
        if t.text == open {
            depth += 1;
        }
        if t.text == close {
            depth -= 1;
            if depth == 0 {
                return Some(i);
            }
        }
    }
    None
}

fn signature(tokens: &[Token]) -> String {
    // Go's strings.NewReplacer consumes non-overlapping pairs in a single pass.
    let joined = tokens
        .iter()
        .map(|t| t.text)
        .collect::<Vec<_>>()
        .join(&b' ');
    let mut bytes = Vec::new();
    let mut rest = joined.as_slice();
    while !rest.is_empty() && bytes.len() <= 512 {
        match rest {
            [b' ', c @ (b'(' | b')' | b',' | b'<' | b'>' | b'[' | b']'), ..]
            | [c @ (b'(' | b'<' | b'~'), b' ', ..] => {
                bytes.push(*c);
                rest = &rest[2..];
            }
            _ => {
                bytes.push(rest[0]);
                rest = &rest[1..];
            }
        }
    }
    if bytes.len() > 512 {
        format!("{}…", String::from_utf8_lossy(&bytes[..512]))
    } else {
        String::from_utf8_lossy(&bytes).into_owned()
    }
}

fn methods(t: &[Token]) -> Vec<Method> {
    let mut out = Vec::new();
    let (mut seg, mut i) = (0, 0);
    while i < t.len() {
        match t[i].text {
            b"{" => {
                let Some(end) = matching(t, i, b"}") else {
                    break;
                };
                i = end;
                seg = i + 1;
            }
            b";" => seg = i + 1,
            b"(" if i > seg && ident(t[i - 1].text[0]) => {
                let Some(end) = matching(t, i, b")") else {
                    break;
                };
                if end + 1 < t.len()
                    && matches!(t[end + 1].text, b"{" | b";")
                    && !t[seg..i]
                        .iter()
                        .any(|x| matches!(x.text, b"=" | b"#" | b"class"))
                {
                    let mut name = String::from_utf8_lossy(t[i - 1].text).into_owned();
                    if i >= 2 && t[i - 2].text == b"~" {
                        name.insert(0, '~');
                    }
                    out.push(Method {
                        name,
                        signature: signature(&t[seg..=end]),
                        line: t[i - 1].line,
                    });
                }
                i = end;
            }
            _ => {}
        }
        i += 1;
    }
    out
}

pub fn parse(source: &str, file: &str, root: &str) -> Vec<Class> {
    parse_tokens(&lex(source.as_bytes()), file, root)
}

pub(crate) fn parse_file(
    source: &str,
    file: &str,
    root: &str,
) -> (Vec<Class>, Vec<crate::references::Reference>, bool) {
    let tokens = lex(source.as_bytes());
    let classes = parse_tokens(&tokens, file, root);
    let (references, truncated) = crate::references::index_calls(&tokens, &classes);
    (classes, references, truncated)
}

fn parse_tokens(t: &[Token], file: &str, root: &str) -> Vec<Class> {
    let module = file
        .split(['/', '\\'])
        .find(|part| {
            matches!(
                part.to_ascii_lowercase().as_str(),
                "1_core" | "2_gamelib" | "3_game" | "4_world" | "5_mission"
            )
        })
        .unwrap_or_default();
    let mut classes = Vec::new();
    for (i, pair) in t.windows(2).enumerate() {
        if pair[0].text != b"class" || !ident(pair[1].text[0]) {
            continue;
        }
        let mut j = i + 2;
        let mut base = String::new();
        if j + 1 < t.len() && matches!(t[j].text, b":" | b"extends") {
            base = String::from_utf8_lossy(t[j + 1].text).into_owned();
            j += 2;
        }
        while j < t.len() && j - i < 64 && !matches!(t[j].text, b"{" | b";") {
            j += 1;
        }
        if j >= t.len() || t[j].text != b"{" {
            continue;
        }
        let Some(end) = matching(t, j, b"}") else {
            continue;
        };
        classes.push(Class {
            name: String::from_utf8_lossy(pair[1].text).into_owned(),
            base,
            modded: i > 0 && t[i - 1].text == b"modded",
            file: file.into(),
            line: pair[0].line,
            module: module.into(),
            methods: methods(&t[j + 1..end]),
            root: root.into(),
        });
    }
    classes
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn declarations_and_go_spacing() {
        let classes = parse(
            r#"// class Fake {}
modded class A extends B {
    string s = "class Fake {}";
    int x = Compute();
    /* hidden
    */ override void Foo(array<int> a, int b = F()) { Call(); }
    ~A();
    class Inner : Base {}
}"#,
            r"scripts\4_World\a.c",
            "mod",
        );
        assert_eq!(classes.len(), 2);
        let c = &classes[0];
        assert!(c.modded);
        assert_eq!((&*c.base, &*c.module, c.line), ("B", "4_World", 2));
        assert_eq!(c.methods.len(), 2);
        assert_eq!(c.methods[0].line, 6);
        assert_eq!(
            c.methods[0].signature,
            "override void Foo( array< int> a, int b = F())"
        );
        assert_eq!(c.methods[1].name, "~A");
        assert_eq!(classes[1].base, "Base");
    }

    #[test]
    fn incomplete_declarations_and_comments() {
        let classes = parse(
            "class F; class A { void Good(); void Bad( } class B { /* }",
            "a.c",
            "r",
        );
        assert_eq!(classes.len(), 1);
        assert_eq!(classes[0].methods[0].name, "Good");
    }

    #[test]
    fn truncates_signature_in_bytes() {
        let source = format!("class A {{ void F(string s = \"{}\"); }}", "x".repeat(600));
        let classes = parse(&source, "", "");
        let sig = &classes[0].methods[0].signature;
        assert_eq!(sig.len(), 515);
        assert!(sig.ends_with('…'));
    }
}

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
    lex_checked(s).0
}

pub(crate) type LexError = (usize, &'static str);
pub(crate) fn lex_checked(s: &[u8]) -> (Vec<Token<'_>>, Option<LexError>) {
    let mut error = None;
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
                let mut closed = false;
                while i < s.len() {
                    if s[i..].starts_with(b"*/") {
                        i += 2;
                        closed = true;
                        break;
                    }
                    line += usize::from(s[i] == b'\n');
                    i += 1;
                }
                if !closed {
                    error = Some((ln, "Unclosed block comment"));
                }
                continue;
            }
            b'"' | b'\'' => {
                let mut closed = false;
                while i < s.len() {
                    let ch = s[i];
                    if ch == b'\\' && i + 1 < s.len() {
                        i += 1;
                    }
                    line += usize::from(s[i] == b'\n');
                    i += 1;
                    if ch == c {
                        closed = true;
                        break;
                    }
                }
                if !closed {
                    error = Some((ln, "Unclosed quoted string"));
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
    (out, error)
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

#[derive(Clone, Debug)]
pub(crate) struct Region {
    pub from: usize,
    pub to: usize,
    pub calls: Vec<String>,
}

type Regions = Vec<Vec<Option<Region>>>;
const MAX_REGIONS: usize = 20_000;
const MAX_CALLS: usize = 24;

pub(crate) fn balanced(tokens: &[Token]) -> bool {
    let mut stack = Vec::new();
    for token in tokens {
        match token.text {
            b"{" => stack.push(b'}'),
            b"(" => stack.push(b')'),
            b"[" => stack.push(b']'),
            b"}" | b")" | b"]" if stack.pop() != Some(token.text[0]) => return false,
            _ => {}
        }
    }
    stack.is_empty()
}

fn call_names(tokens: &[Token]) -> Vec<String> {
    let mut calls = Vec::new();
    for (i, pair) in tokens.windows(2).enumerate() {
        if pair[1].text != b"(" || (i > 0 && tokens[i - 1].text == b"new") {
            continue;
        }
        let Ok(name) = std::str::from_utf8(pair[0].text) else {
            continue;
        };
        if !crate::references::valid_ident(name)
            || matches!(
                name,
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
            || calls.iter().any(|previous| previous == name)
        {
            continue;
        }
        calls.push(name.to_owned());
        if calls.len() == MAX_CALLS {
            break;
        }
    }
    calls.shrink_to_fit();
    calls
}

fn methods(
    t: &[Token],
    mut regions: Option<&mut Vec<Option<Region>>>,
    remaining: &mut usize,
) -> Vec<Method> {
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
                    if let Some(rows) = regions.as_deref_mut() {
                        let region = if *remaining == 0 {
                            None
                        } else {
                            *remaining -= 1;
                            let (last, calls) = if t[end + 1].text == b"{" {
                                // Delimiters have already been checked for this file.
                                let last =
                                    matching(t, end + 1, b"}").expect("balanced method body");
                                (last, call_names(&t[end + 2..last]))
                            } else {
                                (end + 1, Vec::new())
                            };
                            Some(Region {
                                from: t[seg].line,
                                to: t[last].line,
                                calls,
                            })
                        };
                        rows.push(region);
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
    // These vectors live for the entire snapshot. Most classes have only
    // a few declarations, so avoid retaining spare capacity in every class.
    if let Some(rows) = regions {
        rows.shrink_to_fit();
    }
    out.shrink_to_fit();
    out
}

pub fn parse(source: &str, file: &str, root: &str) -> Vec<Class> {
    parse_tokens(&lex(source.as_bytes()), file, root, None)
}

type ParsedFile = (
    Vec<Class>,
    Vec<crate::references::Reference>,
    bool,
    Regions,
    Vec<crate::validate::Finding>,
);
pub(crate) fn parse_file_with_regions(source: &str, file: &str, root: &str) -> ParsedFile {
    let (tokens, error) = lex_checked(source.as_bytes());
    let issues = crate::validate::token_issues(&tokens, error, file);
    let mut regions = Vec::new();
    let collect = issues.is_empty().then_some(&mut regions);
    let classes = parse_tokens(&tokens, file, root, collect);
    let (references, truncated) = crate::references::index_calls(&tokens, &classes);
    (classes, references, truncated, regions, issues)
}

#[cfg(test)]
pub(crate) fn parse_file(
    source: &str,
    file: &str,
    root: &str,
) -> (Vec<Class>, Vec<crate::references::Reference>, bool) {
    let (classes, references, truncated, _, _) = parse_file_with_regions(source, file, root);
    (classes, references, truncated)
}

pub(crate) fn module(file: &str) -> &str {
    file.split(['/', '\\'])
        .find(|part| {
            matches!(
                part.to_ascii_lowercase().as_str(),
                "1_core" | "2_gamelib" | "3_game" | "4_world" | "5_mission"
            )
        })
        .unwrap_or_default()
}

fn parse_tokens(
    t: &[Token],
    file: &str,
    root: &str,
    mut regions: Option<&mut Regions>,
) -> Vec<Class> {
    let mut remaining = MAX_REGIONS;
    let module = module(file);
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
        let rows = regions.as_deref_mut().map(|all| {
            all.push(Vec::new());
            all.last_mut().unwrap()
        });
        classes.push(Class {
            name: String::from_utf8_lossy(pair[1].text).into_owned(),
            base,
            modded: i > 0 && t[i - 1].text == b"modded",
            file: file.into(),
            line: pair[0].line,
            module: module.into(),
            methods: methods(&t[j + 1..end], rows, &mut remaining),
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

#[cfg(test)]
mod region_tests {
    use super::*;
    #[test]
    fn aligns_classes_methods_and_calls() {
        let source = r#"class Empty {}
class A {
    override void
    Run(int n=Default()) {
        if (Test()) { new Obj(); obj.Call(); Call(); call(); }
        string s="Fake()"; // Ignore()
    }
    proto void Native()
    ;
}"#;
        let (_, _, _, regions, _) = parse_file_with_regions(source, "", "");
        assert!(regions[0].is_empty());
        let body = regions[1][0].as_ref().unwrap();
        assert_eq!((body.from, body.to), (3, 7));
        assert_eq!(body.calls, ["Test", "Call", "call"]);
        let proto = regions[1][1].as_ref().unwrap();
        assert_eq!((proto.from, proto.to), (8, 9));
        assert!(proto.calls.is_empty());
    }
    #[test]
    fn malformed_source_keeps_declarations_without_regions() {
        for suffix in ["/*", "([)]", "{", "}", "'bad", r#""bad\""#] {
            let src = format!("class A {{ void F(); }} {suffix}");
            let (classes, _, _, regions, _) = parse_file_with_regions(&src, "", "");
            assert_eq!(classes.len(), 1);
            assert!(regions.is_empty());
        }
    }
    #[test]
    fn bounds_calls_and_regions() {
        let calls = (0..30).map(|i| format!("F{i}();")).collect::<String>();
        let src = format!(
            "class A {{ void Run() {{ {calls} }} }} class B {{ {} }}",
            "void M();".repeat(MAX_REGIONS)
        );
        let (_, _, _, regions, _) = parse_file_with_regions(&src, "", "");
        assert_eq!(regions[0][0].as_ref().unwrap().calls.len(), 24);
        assert!(regions[1][MAX_REGIONS - 2].is_some());
        assert!(regions[1][MAX_REGIONS - 1].is_none());
    }
}

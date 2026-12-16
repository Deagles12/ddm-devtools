use crate::{
    parser,
    source::{read_text, resolve},
    validate::{issues, Finding},
};
use serde_json::{json, Value};
use std::{
    collections::{BTreeSet, HashMap, HashSet},
    path::{Path, PathBuf},
};
use walkdir::WalkDir;

fn cap(n: i64) -> usize {
    if n <= 0 {
        20
    } else {
        n.min(100) as usize
    }
}
fn lower(p: &Path) -> String {
    p.file_name()
        .unwrap_or_default()
        .to_string_lossy()
        .to_lowercase()
}
fn ext(name: &str) -> &str {
    name.rsplit_once('.').map_or("", |(_, e)| e)
}
enum Skip {
    Link,
    Unreadable,
}
fn tree(root: &Path, all: bool) -> impl Iterator<Item = Result<PathBuf, Skip>> {
    let mut walk = WalkDir::new(root)
        .min_depth(1)
        .follow_root_links(false)
        .sort_by_file_name()
        .into_iter();
    std::iter::from_fn(move || loop {
        let Ok(entry) = walk.next()? else {
            return Some(Err(Skip::Unreadable));
        };
        let p = entry.path();
        let dir = entry.file_type().is_dir();
        if !all
            && dir
            && matches!(
                lower(p).as_str(),
                ".git" | ".svn" | ".hg" | "node_modules" | "__pycache__" | ".venv" | "target"
            )
        {
            walk.skip_current_dir();
            continue;
        }
        if entry.path_is_symlink() || dunce::canonicalize(p).as_deref().ok() != Some(p) {
            if dir {
                walk.skip_current_dir()
            }
            return Some(Err(Skip::Link));
        }
        if all || !dir {
            return Some(Ok(entry.into_path()));
        }
    })
}

fn xml(text: &str, p: &Path, mut emit: impl FnMut(Finding)) {
    use quick_xml::{events::Event, Reader};
    let mut report = |kind: &str, message: String| {
        emit(Finding {
            file: p.display().to_string(),
            line: 0,
            kind: kind.into(),
            message,
        })
    };
    let mut reader = Reader::from_str(text);
    reader.config_mut().expand_empty_elements = true;
    let mut root = String::new();
    let mut depth = 0usize;
    let mut names = HashSet::new();
    loop {
        match reader.read_event() {
            Ok(Event::Start(tag)) => {
                depth += 1;
                let local = tag.local_name();
                if depth == 1 {
                    if !root.is_empty() {
                        report("xml", "Multiple root elements".into())
                    }
                    root = String::from_utf8_lossy(local.as_ref()).into_owned();
                }
                let mut name = String::new();
                for attr in tag.attributes() {
                    let attr = match attr {
                        Ok(a) => a,
                        Err(e) => {
                            report("xml", e.to_string());
                            return;
                        }
                    };
                    let value = match attr.decode_and_unescape_value(reader.decoder()) {
                        Ok(v) => v,
                        Err(e) => {
                            report("xml", e.to_string());
                            return;
                        }
                    };
                    if attr.key.local_name().as_ref() == b"name" {
                        name = value.into_owned()
                    }
                }
                if depth == 2 && root == "types" && local.as_ref() == b"type" {
                    if name.is_empty() {
                        report("types", "type without name".into())
                    } else if !names.insert(name.to_lowercase()) {
                        report("types", format!("Duplicate type name: {name}"))
                    }
                }
            }
            Ok(Event::End(_)) => depth -= 1,
            Ok(Event::Eof) => break,
            Err(e) => {
                use quick_xml::errors::IllFormedError;
                let line = 1 + text
                    .as_bytes()
                    .iter()
                    .take(reader.buffer_position() as usize)
                    .filter(|&&b| b == b'\n')
                    .count();
                let message = match e {
                    quick_xml::Error::IllFormed(IllFormedError::MismatchedEndTag {
                        expected,
                        found,
                    }) => format!("element <{expected}> closed by </{found}>"),
                    quick_xml::Error::IllFormed(IllFormedError::UnmatchedEndTag(tag)) => {
                        format!("unexpected end element </{tag}>")
                    }
                    _ => e.to_string(),
                };
                report("xml", format!("XML syntax error on line {line}: {message}"));
                return;
            }
            _ => {}
        }
    }
    if depth != 0 {
        let line = 1 + text.bytes().filter(|&b| b == b'\n').count();
        report(
            "xml",
            format!("XML syntax error on line {line}: unexpected EOF"),
        );
        return;
    }
    if root.is_empty() {
        report("xml", "No root element".into())
    }
    if lower(p).starts_with("types") && root != "types" {
        report("types", "Expected <types> root; verify file purpose".into())
    }
}

pub fn audit_mod(roots: &[PathBuf], path: &str, limit: i64) -> Result<Value, String> {
    let root = resolve(roots, path)?;
    if !root.is_dir() {
        return Err("audit path must be a directory".into());
    }
    let (mut files, mut skipped, mut keys, mut signatures, mut total) = (0, 0, 0, 0, 0usize);
    let mut pbos = Vec::new();
    let mut sigs = BTreeSet::new();
    let mut rows = Vec::new();
    let mut counts = HashMap::new();
    let mut add = |f: Finding| {
        total += 1;
        *counts.entry(f.kind.clone()).or_insert(0usize) += 1;
        if rows.len() < cap(limit) {
            rows.push(f)
        }
    };
    for entry in tree(&root, false) {
        if matches!(entry, Err(Skip::Link)) {
            continue;
        }
        let Ok(p) = entry else {
            skipped += 1;
            continue;
        };
        let name = lower(&p);
        match ext(&name) {
            "pbo" => {
                pbos.push(p);
                continue;
            }
            "bikey" => {
                keys += 1;
                continue;
            }
            "bisign" => {
                signatures += 1;
                sigs.insert(p.to_string_lossy().to_lowercase());
                continue;
            }
            "xml" | "c" => {}
            _ if name == "model.cfg" || name == "config.cpp" => {}
            _ => continue,
        }
        if files >= 100000 {
            return Err("audit file limit reached".into());
        }
        let Ok(text) = read_text(&p) else {
            skipped += 1;
            continue;
        };
        files += 1;
        if ext(&name) == "xml" {
            xml(&text, &p, &mut add)
        } else {
            issues(&text, &p).into_iter().for_each(&mut add)
        }
    }
    let mut packaging = |p: &Path, m: &str| {
        add(Finding {
            file: p.display().to_string(),
            kind: "packaging".into(),
            line: 0,
            message: m.into(),
        })
    };
    for p in &pbos {
        let prefix = p.to_string_lossy().to_lowercase() + ".";
        if !sigs.range(prefix.clone()..).next().is_some_and(|s| {
            s.starts_with(&prefix) && Path::new(s).parent() == Path::new(&prefix).parent()
        }) {
            packaging(p, "No adjacent <pbo>.<key>.bisign found")
        }
    }
    if !pbos.is_empty() && keys == 0 {
        packaging(&root, "PBOs found but no .bikey in audit directory")
    }
    Ok(
        json!({"path":root,"files_checked":files,"files_skipped":skipped,"findings":rows,"total_findings":total,"counts":counts,"pbo_count":pbos.len(),"bisign_count":signatures,"bikey_count":keys,"truncated":total>rows.len(),"note":"Heuristic checks only: no Enforce compilation, macro preprocessing, P3D parsing or cryptographic verification; conditional macros may cause false positives"}),
    )
}

fn virtual_path(raw: &str) -> Option<String> {
    let raw = raw.trim().replace('\\', "/");
    if raw.len() > 2048 || raw.contains([':', '\0', '\r', '\n']) || raw.starts_with("//") {
        return None;
    }
    let mut parts = Vec::new();
    for s in raw.split('/') {
        match s {
            "." | ".." => return None,
            "" => {}
            _ => parts.push(s),
        }
    }
    (!parts.is_empty()).then(|| parts.join("/").to_lowercase())
}
fn asset(s: &str) -> bool {
    matches!(
        ext(s),
        "p3d"
            | "paa"
            | "rvmat"
            | "layout"
            | "edds"
            | "ogg"
            | "wav"
            | "wss"
            | "emat"
            | "imageset"
            | "tga"
            | "png"
            | "dds"
    )
}
pub fn asset_audit(
    roots: &[PathBuf],
    path: &str,
    limit: i64,
    prefix: &str,
) -> Result<Value, String> {
    let root = resolve(roots, path)?;
    if !root.is_dir() {
        return Err("path must be a directory".into());
    }
    let prefix = virtual_path(prefix).ok_or("explicit virtual prefix required (example: MyMod)")?;
    let boundary = format!("{prefix}/");
    let mut sources = Vec::new();
    let mut files = HashMap::<String, Vec<PathBuf>>::new();
    let (mut visited, mut skipped, mut truncated) = (0, 0, false);
    for entry in tree(&root, false) {
        let Ok(p) = entry else {
            skipped += 1;
            continue;
        };
        if visited >= 100000 {
            truncated = true;
            break;
        }
        visited += 1;
        if !p.is_file() {
            skipped += 1;
            continue;
        }
        let name = lower(&p);
        if asset(&name) {
            if let Some(key) = p
                .strip_prefix(&root)
                .ok()
                .and_then(|r| virtual_path(&r.to_string_lossy()))
            {
                files.entry(key).or_default().push(p.clone())
            } else {
                skipped += 1
            }
        }
        if matches!(
            ext(&name),
            "cpp" | "cfg" | "rvmat" | "layout" | "c" | "imageset"
        ) {
            sources.push(p)
        }
    }
    let (
        mut checked,
        mut total,
        mut missing,
        mut ambiguous,
        mut invalid,
        mut resolved,
        mut external,
    ) = (0, 0, 0usize, 0usize, 0usize, 0, 0);
    let mut rows = Vec::new();
    for p in sources {
        if total >= 200000 {
            truncated = true;
            break;
        }
        let Ok(text) = read_text(&p) else {
            skipped += 1;
            continue;
        };
        let (tokens, error) = parser::lex_checked(text.as_bytes());
        if error.is_some() {
            skipped += 1
        }
        checked += 1;
        let mut seen = HashSet::new();
        for token in tokens {
            let Ok(raw) = std::str::from_utf8(token.text) else {
                continue;
            };
            let Some(value) = raw.strip_prefix('"').and_then(|s| s.strip_suffix('"')) else {
                continue;
            };
            if !asset(&value.to_lowercase()) {
                continue;
            }
            let key = virtual_path(value);
            if !seen.insert(key.as_deref().unwrap_or(value).to_owned()) {
                continue;
            }
            if total >= 200000 {
                truncated = true;
                break;
            }
            total += 1;
            let mut collision = None;
            let kind = if let Some(key) = key {
                let Some(rel) = key.strip_prefix(&boundary) else {
                    external += 1;
                    continue;
                };
                match files.get(rel) {
                    None => {
                        missing += 1;
                        if truncated || skipped > 0 {
                            "unconfirmed_local_asset"
                        } else {
                            "missing_local_asset"
                        }
                    }
                    Some(v) if v.len() == 1 => {
                        resolved += 1;
                        continue;
                    }
                    Some(v) => {
                        ambiguous += 1;
                        collision = Some(v);
                        "ambiguous_case_collision"
                    }
                }
            } else {
                invalid += 1;
                "invalid_virtual_path"
            };
            if rows.len() < cap(limit).min(50) {
                let mut chars = value.trim().chars();
                let mut reference = chars.by_ref().take(400).collect::<String>();
                if chars.next().is_some() {
                    reference.push('…')
                }
                let mut row = json!({"file":p,"line":token.line,"reference":reference,"kind":kind});
                if let Some(v) = collision {
                    row["candidate_count"] = json!(v.len());
                    row["candidates"] = json!(v[..v.len().min(5)])
                }
                rows.push(row)
            }
        }
    }
    let out = json!({"root":root,"prefix":prefix,"source_files_checked":checked,"files_visited":visited,"references":total,"local_references":total-invalid-external,"resolved_local":resolved,"not_found_local":missing,"external_or_unqualified":external,"ambiguous":ambiguous,"invalid_paths":invalid,"skipped_files":skipped,"scan_truncated":truncated,"findings":rows,"findings_truncated":missing+ambiguous+invalid>rows.len(),"note":"Quoted path audit against an explicit virtual prefix only. External or unqualified references are not verified. No P3D/PAA/PBO binary parsing, macro evaluation or runtime asset loading."});
    crate::trim_rows(out, &["findings"])
}

fn published(text: &str) -> String {
    let tokens = parser::lex(text.as_bytes());
    let mut ids = tokens
        .windows(4)
        .filter(|w| w[0].text == b"publishedid" && w[1].text == b"=" && w[3].text == b";");
    let Some(first) = ids.next() else {
        return String::new();
    };
    if ids.next().is_some() {
        return String::new();
    }
    String::from_utf8_lossy(first[2].text).into_owned()
}
pub fn release_check(
    roots: &[PathBuf],
    path: &str,
    limit: i64,
    workshop_id: &str,
) -> Result<Value, String> {
    let root = resolve(roots, path)?;
    if !workshop_id.is_empty()
        && (!workshop_id.bytes().all(|b| b.is_ascii_digit())
            || workshop_id.parse::<u64>().unwrap_or_default() == 0)
    {
        return Err("workshop_id must be a nonzero decimal ID".into());
    }
    let audit = audit_mod(roots, path, limit.min(20))?;
    let mut checks = Vec::new();
    let mut add = |name: &str, status: &str, detail: &str| {
        checks.push(json!({"name":name,"status":status,"detail":detail}))
    };
    let mut id = String::new();
    for name in ["mod.cpp", "meta.cpp", "Addons", "Keys"] {
        let p = root.join(name);
        let present = dunce::canonicalize(&p).is_ok_and(|v| {
            v.starts_with(&root)
                && if matches!(name, "Addons" | "Keys") {
                    v.is_dir()
                } else {
                    v.is_file()
                }
        });
        if present {
            add(name, "PASS", "Present in release directory");
            if name == "meta.cpp" {
                if let Ok(text) = read_text(&p) {
                    id = published(&text)
                }
            }
        } else {
            add(name, "FAIL", "Missing or incorrect file type")
        }
    }
    if workshop_id.is_empty() {
        add(
            "workshop_identity",
            "NOT_TESTED",
            "No owner-confirmed expected ID; recorded metadata alone does not prove identity",
        )
    } else if id != workshop_id {
        add(
            "workshop_identity",
            "FAIL",
            &format!("Expected {workshop_id}; missing, ambiguous or different publishedid: {id}"),
        )
    } else {
        add(
            "workshop_identity",
            "PASS",
            "Metadata matches caller-provided ID; external Workshop identity not verified",
        )
    }
    if audit["pbo_count"] == 0 {
        add("pbo_presence", "FAIL", "No PBO found")
    } else {
        add("pbo_presence", "PASS", "PBO files found")
    }
    if audit["total_findings"] != 0 || audit["files_skipped"] != 0 {
        add(
            "static_audit",
            "FAIL",
            "Audit findings or skipped files; inspect audit results",
        )
    } else {
        add(
            "static_audit",
            "PASS",
            "No findings from advisory audit; not a compiler or signature verifier",
        )
    }
    let mut unsafe_entry = false;
    let mut incomplete = false;
    for entry in tree(&root, true) {
        match entry {
            Err(Skip::Unreadable) => {
                incomplete = true;
                break;
            }
            Err(Skip::Link) => unsafe_entry = true,
            Ok(p) => unsafe_entry |= ext(&lower(&p)) == "biprivatekey",
        }
    }
    if incomplete {
        add(
            "private_key_exclusion",
            "NOT_TESTED",
            "Release tree could not be fully inspected",
        )
    } else if unsafe_entry {
        add(
            "private_key_exclusion",
            "FAIL",
            "Private signing key or unverified symlink found in release tree",
        )
    } else {
        add(
            "private_key_exclusion",
            "PASS",
            "No .biprivatekey files or symlinks found",
        )
    }
    for name in [
        "fresh_build",
        "enforce_compilation",
        "cryptographic_signatures",
        "client_server_runtime_qa",
        "workshop_publication",
    ] {
        add(
            name,
            "NOT_TESTED",
            "Requires external official tools or verified runtime evidence",
        )
    }
    Ok(
        json!({"path":root,"checks":checks,"audit":audit,"release_ready":false,"note":"Read-only static preflight. External verification is mandatory; NOT_TESTED is not PASS."}),
    )
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs;
    #[test]
    fn xml_and_package() {
        let mut rows = Vec::new();
        xml(
            r#"<types><type name="A"/><type name="a"/><type/></types>"#,
            Path::new("types.xml"),
            |f| rows.push(f),
        );
        assert_eq!(rows.len(), 2);
        assert_eq!(rows[0].message, "Duplicate type name: a");
        xml("<x>", Path::new("x.xml"), |f| rows.push(f));
        assert_eq!(rows[2].kind, "xml");
        assert_eq!(published("publishedid=1;publishedid=1;"), "");
    }
    #[test]
    fn bounded_inventory_and_release() {
        let root = std::env::temp_dir().join(format!(
            "ddm-audits-{}-{}",
            std::process::id(),
            std::time::SystemTime::now()
                .duration_since(std::time::UNIX_EPOCH)
                .unwrap()
                .as_nanos()
        ));
        fs::create_dir(&root).unwrap();
        let root = dunce::canonicalize(root).unwrap();
        let roots = std::slice::from_ref(&root);
        for d in ["Keys", "Addons", "target"] {
            fs::create_dir(root.join(d)).unwrap()
        }
        for f in [
            "Keys/a.bikey",
            "Addons/test.pbo",
            "Addons/Test.pbo.key.bisign",
            "target/x.biprivatekey",
            "mod.cpp",
            "a.paa",
        ] {
            fs::write(root.join(f), "").unwrap()
        }
        fs::write(
            root.join("meta.cpp"),
            "/* publishedid=2; */ publishedid=42;",
        )
        .unwrap();
        fs::write(
            root.join("config.cpp"),
            r#""Mod/a.paa" "MOD/a.paa" "Mod/b.paa" "Mod2/c.paa" "../x.paa""#,
        )
        .unwrap();
        let assets = asset_audit(roots, ".", 1, "Mod").unwrap();
        assert_eq!(assets["references"], 4);
        assert_eq!(assets["resolved_local"], 1);
        assert_eq!(assets["invalid_paths"], 1);
        assert_eq!(assets["external_or_unqualified"], 1);
        assert_eq!(assets["findings_truncated"], true);
        assert!(audit_mod(roots, "..", 1).is_err());
        assert!(release_check(roots, ".", 5, "0").is_err());
        let result = release_check(roots, ".", 5, "42").unwrap();
        assert_eq!(result["checks"][4]["status"], "PASS");
        assert_eq!(result["checks"][6]["status"], "PASS");
        assert_eq!(result["checks"][7]["status"], "FAIL");
        assert_eq!(result["release_ready"], false);
        fs::remove_dir_all(root).unwrap()
    }
}

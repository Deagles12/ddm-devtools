use ddm_core::Index;
use std::{fs, io, path::PathBuf};

struct Fixture(PathBuf);
impl Drop for Fixture {
    fn drop(&mut self) {
        let _ = fs::remove_dir_all(&self.0);
    }
}

#[test]
fn snapshots_reuse_only_unchanged_sources_and_isolate_readers() -> io::Result<()> {
    let path = std::env::temp_dir().join(format!(
        "ddm-snapshot-{}-{}",
        std::process::id(),
        std::time::SystemTime::now()
            .duration_since(std::time::UNIX_EPOCH)
            .unwrap()
            .as_nanos()
    ));
    fs::create_dir(&path)?;
    let temp = Fixture(path);
    let root = dunce::canonicalize(&temp.0)?;
    let source = root.join("4_World");
    fs::create_dir(&source)?;
    fs::create_dir(root.join("target"))?;
    fs::write(root.join("target/skip.c"), "class Ignore {}")?;
    fs::write(root.join("bad.c"), [0xff])?;
    fs::write(source.join("a.C"), "class A { void One() { this.Two(); } }")?;
    fs::write(source.join("b.c"), "class B : A {}")?;
    let roots = [root, source.clone()];
    let first = Index::build(&roots)?;
    assert_eq!((first.counts().files, first.counts().skipped), (2, 1));
    assert_eq!(first.find_references("Two", 0).unwrap()["total"], 1);
    assert_eq!(
        first.search_symbols("One", "", 0, 0, 0).unwrap()["total"],
        1
    );
    fs::write(source.join("a.C"), "class C {}")?;
    let second = Index::refresh(&roots, Some(&first))?;
    assert_eq!((second.counts().parsed, second.counts().hits), (1, 1));
    assert_eq!(
        second.search_symbols("One", "", 0, 0, 0).unwrap()["total"],
        0
    );
    assert_eq!(first.find("A", false, "", true, 1).unwrap()["total"], 1);
    assert_eq!(second.find("A", false, "", true, 1).unwrap()["total"], 0);
    assert_eq!(second.find_references("Two", 0).unwrap()["total"], 0);
    assert_eq!(
        second.describe("C", 1).unwrap()["declarations"][0]["module"],
        "4_World"
    );
    Ok(())
}

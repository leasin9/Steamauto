"""Publish a tested master commit to GitHub and a separate SSH source directory."""
import argparse
import hashlib
import os
from pathlib import Path
import re
import shlex
import subprocess
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parents[1]
BRANCH = "refs/heads/master"
# Never copy the developer's .git, working directory, SSH config or runtime data.
PRIVATE = re.compile(
    r"(^|/)(data|logs|dist|output|\.ssh|\.aws|\.worktrees|\.venv|DEPLOY_LOCAL\.md|"
    r"\.env[^/]*|config\.json|devices\.json|monitor\.json|private-link\.txt|"
    r"[^/]+\.(?:mafile|pem|key|p12|pfx|cer|har|chls\w*|pcap\w*|log|local|bundle|bak))(/|$)",
    re.I,
)


def run(*args, cwd=ROOT, **kwargs):
    subprocess.run(args, cwd=cwd, check=True, **kwargs)


def git(*args, cwd=ROOT):
    return subprocess.check_output(["git", *args], cwd=cwd, text=True).strip()


def require(condition, message):
    if not condition:
        raise SystemExit(message)


def audit(base, rev):
    # Include intermediate commits, even when a file was deleted before HEAD.
    commits = git("rev-list", f"{base}..{rev}").splitlines()
    for sha in commits or [rev]:
        for name in git("ls-tree", "-rz", "--name-only", sha).split("\0"):
            require(not PRIVATE.search(name), f"禁止同步私有路径，检查提交 {sha[:10]}")
        identities = git("show", "-s", "--format=%ae%n%ce", sha)
        require(all(email.endswith("@users.noreply.github.com")
                    for email in identities.splitlines()), "请使用 GitHub noreply 提交邮箱")
    if commits:
        run("gitleaks", "git", "--redact", "--no-banner",
            f"--log-opts=--full-history -m {base}..{rev}", ".")


def prepare(repo, rev, url, server_host):
    # Start with an empty template and import only the selected commit's ancestry.
    run("git", "init", "-q", "--template=", "-b", "master", str(repo))
    run("git", "-c", "core.logAllRefUpdates=false", "fetch", "-q", "--no-tags",
        "--no-write-fetch-head", "--update-head-ok", ROOT.as_uri(),
        f"{rev}:{BRANCH}", cwd=repo)
    run("git", "read-tree", "--reset", "-u", "HEAD", cwd=repo)
    run("git", "remote", "add", "origin", url, cwd=repo)
    run("git", "config", "branch.master.remote", "origin", cwd=repo)
    run("git", "config", "branch.master.merge", BRANCH, cwd=repo)
    run("git", "-c", "core.logAllRefUpdates=false", "update-ref",
        "refs/remotes/origin/master", rev, cwd=repo)
    run("git", "fsck", "--full", cwd=repo)
    require(git("rev-parse", "HEAD", cwd=repo) == rev, "仓库版本不匹配")
    # Reject machine-specific strings that generic credential scanners may miss.
    for name in git("ls-files", "-z", cwd=repo).split("\0"):
        if not name:
            continue
        path = repo / name
        require(not path.is_symlink() and path.is_file(), "仅允许普通文件")
        content = path.read_bytes()
        if b"\0" not in content:
            require(not re.search(rb"[/](?:Users|home)/[^/\s]+/|192\.168\.\d+\.\d+|"
                                  rb"/authorize#[A-Za-z0-9_-]{16,}", content),
                    f"疑似本机路径、内网地址或授权链接，请检查 {name}")
            if server_host and "." in server_host:
                require(server_host.encode() not in content, f"疑似部署地址，请检查 {name}")
    run("gitleaks", "dir", "--redact", "--no-banner", ".", cwd=repo)
    run("go", "test", "./...", cwd=repo)
    run("go", "build", "-o", str(repo.parent / "build"), "./cmd/steamauto", cwd=repo)
    require(not git("status", "--porcelain", "--ignored", cwd=repo), "构建产生了额外文件")


REMOTE = r"""
set -eu
umask 077
mkdir -p /srv/steamauto-source/releases
cd /srv/steamauto-source
test ! -e current || test -L current
stage=$(mktemp -d .incoming.XXXXXXXX)
trap 'rm -rf -- "$stage"' EXIT
cat > "$stage/repo.tar.gz"
echo "$2  $stage/repo.tar.gz" | sha256sum -c -
mkdir "$stage/repo"
tar -xzf "$stage/repo.tar.gz" --no-same-owner -C "$stage/repo"
test "$(cat "$stage/repo/.git/refs/heads/master")" = "$1"
if [ ! -d "releases/$1" ]; then
  mv -T "$stage/repo" "releases/$1"
fi
test "$(cat "releases/$1/.git/refs/heads/master")" = "$1"
ln -s "releases/$1" "$stage/current"
mv -Tf "$stage/current" current
echo "已同步 /srv/steamauto-source/current  $1"
"""


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="只扫描和测试，不推送")
    args = parser.parse_args()
    server = os.getenv("STEAMAUTO_SSH") or subprocess.run(
        ["git", "config", "--local", "--get", "steamauto.ssh"],
        cwd=ROOT, capture_output=True, text=True).stdout.strip()
    if not args.check:
        require(re.fullmatch(r"[\w.][\w.@-]*", server), "请配置 steamauto.ssh 或 STEAMAUTO_SSH")
        run("ssh", "-o", "BatchMode=yes", server, "command -v sha256sum tar mktemp >/dev/null")
    require(git("symbolic-ref", "HEAD") == BRANCH, "请在 master 分支同步")
    require(not git("status", "--porcelain"), "请先检查并提交本次改动")
    url = git("remote", "get-url", "origin")
    require(re.fullmatch(r"(git@github\.com:|https://github\.com/)[\w.-]+/[\w.-]+", url)
            and git("remote", "get-url", "--push", "--all", "origin") == url,
            "请使用不含令牌且推拉一致的 GitHub origin")
    run("git", "fetch", "--no-tags", "origin", BRANCH)
    base, rev = git("rev-parse", "FETCH_HEAD"), git("rev-parse", "HEAD")
    run("git", "merge-base", "--is-ancestor", base, rev)
    audit(base, rev)
    with tempfile.TemporaryDirectory() as tmp:
        repo = Path(tmp) / "repo"
        prepare(repo, rev, url, server.split("@")[-1])
        print("检查通过", rev, flush=True)
        if args.check:
            return
        archive = Path(tmp) / "repo.tar.gz"
        with tarfile.open(archive, "w:gz") as tar:
            tar.add(repo, arcname=".")
        digest = hashlib.sha256(archive.read_bytes()).hexdigest()
        run("git", "push", "--no-follow-tags", "origin", f"{rev}:{BRANCH}")
        require(git("ls-remote", "origin", BRANCH).split()[0] == rev, "远端版本发生变化")
        with archive.open("rb") as stream:
            command = shlex.join(["sh", "-c", REMOTE, "sync", rev, digest])
            run("ssh", "-o", "BatchMode=yes", server, command, stdin=stream)


if __name__ == "__main__":
    main()

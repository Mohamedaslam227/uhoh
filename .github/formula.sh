#!/bin/sh
# Prints the Homebrew formula. Use: formula.sh v1.2.3 checksums.txt
set -eu
tag=$1
sums=$2
download() {
	sum=$(awk -v file="uhoh_$1.tar.gz" '$2 == file { print $1 }' "$sums")
	[ -n "$sum" ] || { echo "no checksum for $1" >&2; exit 1; }
	echo "      url \"https://github.com/Mohamedaslam227/uhoh/releases/download/$tag/uhoh_$1.tar.gz\""
	echo "      sha256 \"$sum\""
}
cat <<END
# Made by .github/formula.sh for each release.
class Uhoh < Formula
  desc "See and manage your Kubernetes clusters and databases in the terminal"
  homepage "https://github.com/Mohamedaslam227/uhoh"
  version "${tag#v}"
  license "MIT"

  on_macos do
    on_arm do
$(download darwin_arm64)
    end
    on_intel do
$(download darwin_amd64)
    end
  end

  on_linux do
    on_arm do
$(download linux_arm64)
    end
    on_intel do
$(download linux_amd64)
    end
  end

  def install
    bin.install "uhoh"
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/uhoh -version")
  end
end
END

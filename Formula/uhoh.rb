# Made by .github/formula.sh for each release.
class Uhoh < Formula
  desc "See and manage your Kubernetes clusters and databases in the terminal"
  homepage "https://github.com/Mohamedaslam227/uhoh"
  version "0.1.0"
  license "MIT"

  on_macos do
    on_arm do
      url "https://github.com/Mohamedaslam227/uhoh/releases/download/v0.1.0/uhoh_darwin_arm64.tar.gz"
      sha256 "5202d13149409280650d81c8c11117c38f12ccd8ef990edcd35b69f6a76db6be"
    end
    on_intel do
      url "https://github.com/Mohamedaslam227/uhoh/releases/download/v0.1.0/uhoh_darwin_amd64.tar.gz"
      sha256 "31efdbace8a72b0338bcd933f7b0d5414db01cd9678e22ec3d6c11e3a0062c52"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/Mohamedaslam227/uhoh/releases/download/v0.1.0/uhoh_linux_arm64.tar.gz"
      sha256 "4063d997c122f1630e741e93200847d60154484ca951ff54252b578ece4bf257"
    end
    on_intel do
      url "https://github.com/Mohamedaslam227/uhoh/releases/download/v0.1.0/uhoh_linux_amd64.tar.gz"
      sha256 "4b9ead76c2b724cb9183d5c25e6f5f9b8a2cdc2aa9151fcf686440bbde4f306b"
    end
  end

  def install
    bin.install "uhoh"
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/uhoh -version")
  end
end

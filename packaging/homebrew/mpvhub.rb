# Official Homebrew Formula template for mpvhub (macOS & Linux).
# Installing via Homebrew avoids browser com.apple.quarantine attributes on macOS
# and places `mpvhub` directly on PATH alongside upstream `brew install mpv`.
#
# Release CI renders the release-specific SHA256 hashes into dist/archives/mpvhub.rb.
class Mpvhub < Formula
  desc "Cross-platform lossless mpv config studio, signed plugin marketplace & phone companion"
  homepage "https://github.com/BeingNoAbility/mpvhub"
  version "__VERSION__"
  license "GPL-3.0-or-later"

  on_macos do
    on_arm do
      url "https://github.com/BeingNoAbility/mpvhub/releases/download/v#{version}/mpvhub-v#{version}-darwin-arm64.tar.gz"
      sha256 "__SHA256_DARWIN_ARM64__"
    end
    on_intel do
      url "https://github.com/BeingNoAbility/mpvhub/releases/download/v#{version}/mpvhub-v#{version}-darwin-amd64.tar.gz"
      sha256 "__SHA256_DARWIN_AMD64__"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/BeingNoAbility/mpvhub/releases/download/v#{version}/mpvhub-v#{version}-linux-arm64.tar.gz"
      sha256 "__SHA256_LINUX_ARM64__"
    end
    on_intel do
      url "https://github.com/BeingNoAbility/mpvhub/releases/download/v#{version}/mpvhub-v#{version}-linux-amd64.tar.gz"
      sha256 "__SHA256_LINUX_AMD64__"
    end
  end

  def install
    bin.install "mpvhub"
    pkgshare.install "mpvhub.lua"
  end

  def caveats
    <<~EOS
      To connect mpvhub to upstream mpv in one step, run:
        mpvhub init
      Or launch the local visual control center directly:
        mpvhub
    EOS
  end

  test do
    assert_match "mpvhub #{version}", shell_output("#{bin}/mpvhub version")
  end
end

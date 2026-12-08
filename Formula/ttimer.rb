class Ttimer < Formula
  desc "Visual interactive countdown timer and command timeout runner"
  homepage "https://github.com/augustgerro/ttimer"
  version "0.1.0"
  license "MIT"

  on_macos do
    url "https://github.com/augustgerro/ttimer/releases/download/v0.1.0/ttimer_0.1.0_darwin_all.tar.gz"
    sha256 "1d00221ef2812b9bbfe5da42de488f6c7f5a5d05b129a860f5ab7646d0087335"
  end

  on_linux do
    on_arm do
      url "https://github.com/augustgerro/ttimer/releases/download/v0.1.0/ttimer_0.1.0_linux_arm64.tar.gz"
      sha256 "a601440b57053cef0e7adaa9c5df75c805f9af686b36f146acc933e4033d0861"
    end
    on_intel do
      url "https://github.com/augustgerro/ttimer/releases/download/v0.1.0/ttimer_0.1.0_linux_amd64.tar.gz"
      sha256 "0f53a80668204832e5836db482528c091e52281a805a672c019b4f635211b526"
    end
  end

  def install
    bin.install "ttimer"
    bin.install_symlink "ttimer" => "t"
  end

  test do
    assert_match "ttimer - Visual Interactive Timer", shell_output("#{bin}/ttimer --help 2>&1")
    assert_equal 0, shell_output("#{bin}/ttimer 0 true; echo $?").to_i
  end
end

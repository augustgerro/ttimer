class Ttimer < Formula
  desc "Visual interactive countdown timer and command timeout runner"
  homepage "https://github.com/augustgerro/ttimer"
  version "0.1.0"
  license "MIT"

  on_macos do
    url "https://github.com/augustgerro/ttimer/releases/download/v0.1.0/ttimer_0.1.0_darwin_all.tar.gz"
    sha256 "050eb88fb343aadb3da56d75941e8fc6629188c4ea5bb4da49225825d86fd11c"
  end

  on_linux do
    on_arm do
      url "https://github.com/augustgerro/ttimer/releases/download/v0.1.0/ttimer_0.1.0_linux_arm64.tar.gz"
      sha256 "c1baf7c29906bf23993a6f982560b9c5b6710b4dfd2585bbfca1c5cb827c3fbe"
    end
    on_intel do
      url "https://github.com/augustgerro/ttimer/releases/download/v0.1.0/ttimer_0.1.0_linux_amd64.tar.gz"
      sha256 "cfc967ef84fe54568f6a7c9e3e100a1368ab363475c89e6549f0da42e79728ea"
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

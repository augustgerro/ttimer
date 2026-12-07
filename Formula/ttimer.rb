class Ttimer < Formula
  desc "Visual interactive countdown timer and command timeout runner"
  homepage "https://github.com/augustgerro/ttimer"
  url "https://github.com/augustgerro/ttimer/archive/refs/tags/v0.1.0.tar.gz"
  sha256 "0000000000000000000000000000000000000000000000000000000000000000"
  license "MIT"
  head "https://github.com/augustgerro/ttimer.git", branch: "master"

  depends_on "go" => :build

  def install
    system "go", "build", *std_go_args(ldflags: "-s -w"), "./cmd/ttimer"
    bin.install_symlink "ttimer" => "t"
  end

  test do
    assert_match "ttimer - Visual Interactive Timer", shell_output("#{bin}/ttimer --help")
    assert_equal 0, shell_output("#{bin}/ttimer 0 true; echo $?").to_i
  end
end

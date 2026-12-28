class Lazydb < Formula
  desc "Terminal database browser and SQL client"
  homepage "https://github.com/LeAlencar/lazydb"
  version "{{.Version}}"
  license "MIT"

  on_macos do
    on_arm do
      url "{{.Assets.darwin_arm64.URL}}"
      sha256 "{{.Assets.darwin_arm64.SHA256}}"

      depends_on arch: :arm64
    end

    on_intel do
      url "{{.Assets.darwin_amd64.URL}}"
      sha256 "{{.Assets.darwin_amd64.SHA256}}"

      depends_on arch: :x86_64
    end
  end

  on_linux do
    on_arm do
      url "{{.Assets.linux_arm64.URL}}"
      sha256 "{{.Assets.linux_arm64.SHA256}}"

      depends_on arch: :arm64
    end

    on_intel do
      url "{{.Assets.linux_amd64.URL}}"
      sha256 "{{.Assets.linux_amd64.SHA256}}"

      depends_on arch: :x86_64
    end
  end

  def install
    bin.install "lazydb"
  end

  test do
    assert_equal "lazydb {{.Tag}}", shell_output("#{bin}/lazydb --version").strip
  end
end

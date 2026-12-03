class ClashNodeProbe < Formula
  desc "Cross-platform Clash/Mihomo node latency & real egress compliance probe CLI"
  homepage "https://github.com/Jax-Lifu/clash-node-probe"
  version "1.0.3"
  license "MIT"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/Jax-Lifu/clash-node-probe/releases/download/v1.0.3/clash-node-probe-darwin-arm64", using: :nounzip
      sha256 "ca09299d49112713f9ceff33c5e5ca9730d360aaaa6318cf7889f1c4145296d3"
    else
      url "https://github.com/Jax-Lifu/clash-node-probe/releases/download/v1.0.3/clash-node-probe-darwin-amd64", using: :nounzip
      sha256 "e677b6b2ee31859ca0c8a524f947585913b2f9bdf31c2ec601e73a639231fe23"
    end
  end

  on_linux do
    if Hardware::CPU.arm?
      url "https://github.com/Jax-Lifu/clash-node-probe/releases/download/v1.0.3/clash-node-probe-linux-arm64", using: :nounzip
      sha256 "23a5a68754453a287b65f392e5ddc4faad422152180253c92beff4ab7eeb6f56"
    else
      url "https://github.com/Jax-Lifu/clash-node-probe/releases/download/v1.0.3/clash-node-probe-linux-amd64", using: :nounzip
      sha256 "6e3a6e777b418be05e9566522593133fb553c705288e4e953e391f3578d357e9"
    end
  end

  def install
    bin.install Dir["clash-node-probe-*"].first => "clash-node-probe"
  end

  def caveats
    <<~EOS
      clash-node-probe automatically connects to a running Clash Verge instance
      or downloads and caches mihomo on demand (no extra dependency required).
    EOS
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/clash-node-probe --version")
  end
end

class ClashNodeProbe < Formula
  desc "Cross-platform Clash/Mihomo node latency & real egress compliance probe CLI"
  homepage "https://github.com/Jax-Lifu/clash-node-probe"
  version "1.1.0"
  license "MIT"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/Jax-Lifu/clash-node-probe/releases/download/v1.1.0/clash-node-probe-darwin-arm64", using: :nounzip
      sha256 "b4c8c04a8e5cdc540a54c9310093fa57ed95282e956beea2b09b6aa8552489f1"
    else
      url "https://github.com/Jax-Lifu/clash-node-probe/releases/download/v1.1.0/clash-node-probe-darwin-amd64", using: :nounzip
      sha256 "9fd916087262567fb7bed00ff8d329aa1ff31cd4939aa88326383e5953443d13"
    end
  end

  on_linux do
    if Hardware::CPU.arm?
      url "https://github.com/Jax-Lifu/clash-node-probe/releases/download/v1.1.0/clash-node-probe-linux-arm64", using: :nounzip
      sha256 "f05490653b5a25230f7c150ecbb3a12c256d8bcd281f03f8c2258d9f120d8609"
    else
      url "https://github.com/Jax-Lifu/clash-node-probe/releases/download/v1.1.0/clash-node-probe-linux-amd64", using: :nounzip
      sha256 "b7f8379a5ea34dbbc26db8bba9e8cdd6cd04d9b9cade5fd06a81a05531cb7c2c"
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

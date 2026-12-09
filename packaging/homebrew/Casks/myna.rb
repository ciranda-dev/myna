cask "myna" do
  version "0.1.0"
  sha256 "fb9e2bef64b5d04a77d43e9e6813c00ccc5a3838e20b5e5a7ea8fa80fb4a0b71"

  url "https://github.com/ciranda-dev/myna/releases/download/v#{version}/Myna-#{version}-macos-universal.dmg"
  name "Myna"
  desc "Post a video once and send it to all your social networks"
  homepage "https://myna.ciranda.dev/"

  livecheck do
    url :url
    strategy :github_latest
  end

  auto_updates true
  depends_on macos: :monterey

  app "myna.app", target: "Myna.app"
  binary "#{appdir}/Myna.app/Contents/MacOS/myna"

  zap trash: [
    "~/Library/Application Support/Myna",
    "~/Library/Caches/dev.ciranda.myna",
    "~/Library/HTTPStorages/dev.ciranda.myna",
    "~/Library/Preferences/dev.ciranda.myna.plist",
    "~/Library/Saved Application State/dev.ciranda.myna.savedState",
    "~/Library/WebKit/dev.ciranda.myna",
  ]
end

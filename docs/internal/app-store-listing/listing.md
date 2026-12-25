# App Store listing (en-US), from mewla.ai

`scripts/app-store-release.py` puts this folder into the next App Store version it makes, with that version's "What's New": the subtitle, promotional text, keywords and description from the .txt files, and the pictures `1-*.jpg` to `7-*.jpg` in that order. It never touches a version that is in review or on sale. It stops before its first write when a text is over Apple's limit or names another mobile platform.

| File | Limit |
| --- | --- |
| subtitle.txt | 30 characters |
| promotional.txt | 170 characters |
| keywords.txt | 100 characters, commas without spaces |
| description.txt | 4000 characters |

Subtitle: "Run AI agents from your phone", because the subtitle counts for search and the slogan is already the first picture's headline. The other candidate: "Naps all day. Ships all night." (exactly 30).

Keywords: no agent, model or other company's names (trademarks, guideline 2.3.7), and no word that the name or subtitle already has. The description names agents as the landing page does.

Pictures: 1320x2868 (6.9", iPhone 17 Pro Max; App Store Connect's `APP_IPHONE_67`), which Apple scales for smaller iPhones. No iPad set: the app is iPhone only. ../store-art/render.sh draws them; ../store-art/README.md says how.

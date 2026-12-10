package rss

import (
	"crypto/sha1"
	"encoding/hex"
	"testing"
)

func TestParseRSSAndAtomFeeds(t *testing.T) {
	rssXML := `<?xml version="1.0" encoding="utf-8"?>
<rss version="2.0">
  <channel>
    <title>PT Favorites</title>
    <item>
      <title>Inception.2010.2160p.UHD.BluRay</title>
      <link>https://pt.example.com/details.php?id=101</link>
      <enclosure url="https://pt.example.com/download.php?id=101&amp;passkey=abc" length="68000000000" type="application/x-bittorrent" />
      <guid isPermaLink="false">pt-101</guid>
      <pubDate>Thu, 10 Dec 2026 10:00:00 +0800</pubDate>
    </item>
    <item>
      <title>Magnet.Entry</title>
      <link>magnet:?xt=urn:btih:0123456789ABCDEF0123456789ABCDEF01234567&amp;dn=Magnet</link>
    </item>
  </channel>
</rss>`
	items, err := ParseFeed([]byte(rssXML))
	if err != nil {
		t.Fatalf("ParseFeed RSS: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(items))
	}
	if items[0].GUID != "pt-101" || items[0].TorrentURL != "https://pt.example.com/download.php?id=101&passkey=abc" || items[0].Size != 68000000000 {
		t.Fatalf("unexpected first item: %+v", items[0])
	}
	if items[1].InfoHash != "0123456789abcdef0123456789abcdef01234567" {
		t.Fatalf("unexpected magnet infohash: %q", items[1].InfoHash)
	}

	atomXML := `<?xml version="1.0" encoding="utf-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry>
    <id>urn:uuid:atom-1</id>
    <title>Anime.EP01</title>
    <link rel="enclosure" type="application/x-bittorrent" href="https://pt.example.com/dl/1.torrent" length="12345"/>
  </entry>
</feed>`
	atomItems, err := ParseFeed([]byte(atomXML))
	if err != nil || len(atomItems) != 1 || atomItems[0].TorrentURL != "https://pt.example.com/dl/1.torrent" {
		t.Fatalf("unexpected Atom parse: items=%+v err=%v", atomItems, err)
	}
}

func TestComputeTorrentInfoHashAndMagnetBase32(t *testing.T) {
	infoDict := []byte("d6:lengthi1024e4:name8:test.mkv12:piece lengthi262144e6:pieces20:12345678901234567890e")
	torrentBytes := append([]byte("d8:announce19:http://tr.local/ann4:info"), infoDict...)
	torrentBytes = append(torrentBytes, 'e')

	got, err := ComputeTorrentInfoHash(torrentBytes)
	if err != nil {
		t.Fatalf("ComputeTorrentInfoHash: %v", err)
	}
	wantSum := sha1.Sum(infoDict)
	want := hex.EncodeToString(wantSum[:])
	if got != want {
		t.Fatalf("infohash mismatch: got %q want %q", got, want)
	}

	if _, err := ComputeTorrentInfoHash([]byte("<html>login required</html>")); err == nil {
		t.Fatalf("expected error on non-torrent HTML")
	}

	b32Hash := ExtractInfoHashFromMagnet("magnet:?xt=urn:btih:MFRGGZDFMZTWQ2LKNNWG23TPOBYXE43U")
	if len(b32Hash) != 40 {
		t.Fatalf("expected 40-char hex hash from base32 magnet, got %q", b32Hash)
	}
}

func TestMatchKeywords(t *testing.T) {
	if !MatchKeywords("Anything 1080p", "", "") {
		t.Fatal("empty include should match")
	}
	if !MatchKeywords("Frieren S01E01 2160p", "2160p,4K", "CAM") {
		t.Fatal("expected include match")
	}
	if MatchKeywords("Movie CAMRip", "", "CAM,TS") {
		t.Fatal("expected exclude rejection")
	}
	if !MatchKeywords("Show.S02E05.WEB-DL", "/S02E\\d+/", "") {
		t.Fatal("expected regex match")
	}
}

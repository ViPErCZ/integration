package pohoda

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/transform"
)

// mserverRequest POSTs a dataPack request to mServer and returns the
// response body. mServer expects Windows-1250 encoded requests and answers
// in Windows-1250; encoding is handled here and in charsetReader.
func (s *Source) mserverRequest(ctx context.Context, body string) (io.ReadCloser, error) {
	encoded, err := io.ReadAll(transform.NewReader(strings.NewReader(body), charmap.Windows1250.NewEncoder()))
	if err != nil {
		return nil, fmt.Errorf("pohoda: encoding request: %w", err)
	}

	url := strings.TrimRight(s.cfg.URL, "/") + "/xml"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(string(encoded)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "text/xml; charset=windows-1250")
	if s.cfg.Username != "" {
		req.SetBasicAuth(s.cfg.Username, s.cfg.Password)
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("pohoda: mServer request: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("pohoda: mServer %s: unexpected status %s", url, resp.Status)
	}
	return resp.Body, nil
}

// charsetReader handles the encodings Pohoda uses in XML declarations.
func charsetReader(charset string, input io.Reader) (io.Reader, error) {
	switch strings.ToLower(charset) {
	case "", "utf-8":
		return input, nil
	case "windows-1250", "cp1250":
		return transform.NewReader(input, charmap.Windows1250.NewDecoder()), nil
	case "iso-8859-2", "latin2":
		return transform.NewReader(input, charmap.ISO8859_2.NewDecoder()), nil
	default:
		return nil, fmt.Errorf("pohoda: unsupported charset %q", charset)
	}
}

// listStockRequest builds the dataPack envelope querying all stock cards.
func listStockRequest(ico, app string) string {
	return `<?xml version="1.0" encoding="Windows-1250"?>
<dat:dataPack id="integrace-stock" ico="` + xmlEscape(ico) + `" application="` + xmlEscape(app) + `" version="2.0"
 xmlns:dat="http://www.stormware.cz/schema/version_2/data.xsd"
 xmlns:lStk="http://www.stormware.cz/schema/version_2/list_stock.xsd"
 xmlns:ftr="http://www.stormware.cz/schema/version_2/filter.xsd">
 <dat:dataPackItem id="i1" version="2.0">
  <lStk:listStockRequest version="2.0" stockVersion="2.0">
   <lStk:requestStock/>
  </lStk:listStockRequest>
 </dat:dataPackItem>
</dat:dataPack>`
}

// listCategoryRequest builds the dataPack envelope querying the e-shop
// category tree.
func listCategoryRequest(ico, app string) string {
	return `<?xml version="1.0" encoding="Windows-1250"?>
<dat:dataPack id="integrace-categories" ico="` + xmlEscape(ico) + `" application="` + xmlEscape(app) + `" version="2.0"
 xmlns:dat="http://www.stormware.cz/schema/version_2/data.xsd"
 xmlns:lCat="http://www.stormware.cz/schema/version_2/list.xsd">
 <dat:dataPackItem id="i1" version="2.0">
  <lCat:listCategoryRequest version="2.0" categoryVersion="2.0">
   <lCat:requestCategory/>
  </lCat:listCategoryRequest>
 </dat:dataPackItem>
</dat:dataPack>`
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
	return r.Replace(s)
}

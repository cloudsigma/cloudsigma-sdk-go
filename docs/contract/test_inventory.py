"""Focused regression tests for the Go syntax-aware inventory extractor."""
import tempfile
import unittest
from pathlib import Path
import subprocess

from inventory import ROUTERS, methods, table

HERE = Path(__file__).resolve().parent


class InventoryParserTests(unittest.TestCase):
    def test_syntax_forms_and_source_metadata(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            pkg = root / 'cloudsigma'
            pkg.mkdir()
            (pkg / 'client.go').write_text('''package cloudsigma
// first line
func (c *Client) Usage() { }
func (c Client) ValueMethod() error { return nil }
type FooService struct{}
func (s *FooService) One(x int) string { return "" }
func (s *FooService) Multi(
 x string,
) (string, error) { return "", nil }
''')
            (pkg / 'client_test.go').write_text('package cloudsigma\nfunc (c *Client) TestOnly() {}\n')
            found = methods(root)
            self.assertEqual(set(found), {'Client.Usage', 'Client.ValueMethod', 'Foo.One', 'Foo.Multi'})
            self.assertEqual(found['Client.Usage'][0], 'cloudsigma/client.go:3')
            self.assertEqual(found['Client.Usage'][1], '()')
            self.assertEqual(found['Client.ValueMethod'][1], '() error')
            self.assertIn('x string', found['Foo.Multi'][1])

    def test_duplicate_and_invalid_syntax_fail(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            pkg = root / 'cloudsigma'
            pkg.mkdir()
            (pkg / 'a.go').write_text('package cloudsigma\nfunc (c *Client) Usage() {}\n')
            (pkg / 'b.go').write_text('package cloudsigma\nfunc (c *Client) Usage() {}\n')
            with self.assertRaises(subprocess.CalledProcessError):
                methods(root)
            (pkg / 'b.go').write_text('package cloudsigma\nfunc (c *Client) Usage( {\n')
            with self.assertRaises(subprocess.CalledProcessError):
                methods(root)

    def test_domain_filtering_anchor_matches_route_section(self):
        from lxml import html
        domain_rows = [row for row in table(ROUTERS) if row[0] == 'domain_filtering']
        self.assertEqual(domain_rows, [['domain_filtering', 'verify-the-result', 'GET', '/{uuid}/domain-filtering/report/']])
        page = html.fromstring('''<html><section id="reading-and-configuring"><p>Examples elsewhere.</p></section>
        <section id="verify-the-result"><p>GET /virtual_routers/$VR_UUID/domain-filtering/report/</p></section></html>''')
        route = page.xpath('//*[@id=$anchor]', anchor=domain_rows[0][1])[0]
        text = ' '.join(route.text_content().split())
        self.assertIn('/virtual_routers/$VR_UUID/domain-filtering/report/', text)
        self.assertFalse(page.xpath('//*[@id="reading-and-configuring"]//text()[contains(., "domain-filtering/report")]'))

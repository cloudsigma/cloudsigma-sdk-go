"""Regression cases for legal Go receiver forms and literal source discovery."""
import subprocess
import tempfile
import unittest
from pathlib import Path

from inventory import methods


class InventoryEdgeTests(unittest.TestCase):
    def test_receiver_wrappers_and_physical_line(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            pkg = root / 'cloudsigma'
            pkg.mkdir()
            source = '''package cloudsigma
type Client struct{}
type DemoService[T any] struct{}
func (x (*Client)) Wrapped() error { return nil }
func (x *(Client)) Nested() {}
func (x (*DemoService[T])) Generic() {}
func (x *DemoService[T]) OrdinaryGeneric() {}
func (x *client) privateReceiver() {}
//line virtual.go:900
func (x Client) Physical() {}
'''
            (pkg / 'case.go').write_text(source)
            found = methods(root)
            self.assertEqual(set(found), {
                'Client.Wrapped', 'Client.Nested', 'Demo.Generic',
                'Demo.OrdinaryGeneric', 'Client.Physical',
            })
            self.assertEqual(found['Client.Wrapped'], ('cloudsigma/case.go:4', '() error'))
            self.assertEqual(found['Client.Physical'][0], 'cloudsigma/case.go:10')

    def test_literal_metacharacter_directory_and_no_sibling_scan(self):
        with tempfile.TemporaryDirectory() as tmp:
            parent = Path(tmp)
            root = parent / 'sdk[2026]'
            pkg = root / 'cloudsigma'
            pkg.mkdir(parents=True)
            (pkg / 'ok.go').write_text('package cloudsigma\nfunc (c *Client) Found() {}\n')
            lookalike = parent / 'sdk2' / 'cloudsigma'
            lookalike.mkdir(parents=True)
            (lookalike / 'bad.go').write_text('package cloudsigma\nfunc (c *Client) Wrong() {}\n')
            self.assertEqual(set(methods(root)), {'Client.Found'})

    def test_duplicate_fails_and_nonregular_go_is_not_followed(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            pkg = root / 'cloudsigma'
            pkg.mkdir()
            text = 'package cloudsigma\nfunc (c *Client) Same() {}\n'
            (pkg / 'a.go').write_text(text)
            (pkg / 'b.go').write_text(text)
            with self.assertRaises(subprocess.CalledProcessError):
                methods(root)
            (pkg / 'b.go').unlink()
            external = root / 'outside.go'
            external.write_text('package cloudsigma\nfunc (c *Client) External() {}\n')
            try:
                (pkg / 'link.go').symlink_to(external)
            except OSError:
                pass
            self.assertEqual(set(methods(root)), {'Client.Same'})

    def test_missing_source_directory_fails_closed(self):
        with tempfile.TemporaryDirectory() as tmp:
            with self.assertRaises(subprocess.CalledProcessError):
                methods(Path(tmp))

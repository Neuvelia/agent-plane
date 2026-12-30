"""Offline checks for REL1-AC20. Run python3 -B desktop/e2e/test_netcapture.py."""
import socket
import struct
import threading
import unittest
from unittest.mock import Mock, patch

import netcapture


# roadmap: REL1-AC20
class CaptureHealth(unittest.TestCase):
    def setUp(self):
        self.socket = Mock()
        self.socket.getsockopt.return_value = struct.pack("=II", 20, 0)
        self.resume = threading.Event()

    def start_capture(self, receive):
        # Gate the first read until stop requests a drain, without sleeps.
        def read(size):
            if not self.resume.wait(2):
                raise AssertionError("receiver was never released")
            return receive(size)

        self.socket.recvfrom.side_effect = read
        with patch.object(socket, "AF_PACKET", 17, create=True), patch.object(socket, "socket", return_value=self.socket):
            capture = netcapture.Capture()
        capture.stopping = self.resume
        return capture

    def test_drains_queued_packets_before_checking_statistics(self):
        packet = bytes(16) + bytes([203, 0, 113, 2])
        receive = Mock(side_effect=[(packet, ("capture0", netcapture.ETH_P_IP)), socket.timeout()])
        capture = self.start_capture(receive)
        self.assertEqual(capture.stop(), [("capture0", "203.0.113.2", "0", None)])
        self.socket.getsockopt.assert_called_once_with(263, 6, 8)
        self.socket.close.assert_called_once()

    def test_receiver_exception_invalidates_capture(self):
        capture = self.start_capture(Mock(side_effect=OSError("read failed")))
        with self.assertRaisesRegex(SystemExit, "capture failed: read failed"):
            capture.stop()
        self.socket.close.assert_called_once()

    def test_dropped_packets_invalidate_capture(self):
        self.socket.getsockopt.return_value = struct.pack("=II", 100, 3)
        capture = self.start_capture(Mock(side_effect=socket.timeout()))
        with self.assertRaisesRegex(SystemExit, "kernel dropped 3 packets"):
            capture.stop()
        self.socket.close.assert_called_once()

    def test_unavailable_statistics_invalidate_capture(self):
        self.socket.getsockopt.side_effect = OSError("no stats")
        capture = self.start_capture(Mock(side_effect=socket.timeout()))
        with self.assertRaisesRegex(SystemExit, "cannot verify packet statistics"):
            capture.stop()
        self.socket.close.assert_called_once()

    def test_no_idle_read_fails_at_deadline_and_closes_socket(self):
        closed = threading.Event()
        self.socket.close.side_effect = closed.set

        def busy(_size):
            if closed.is_set():
                raise OSError("closed")
            return b"", ("lo", 0)

        capture = self.start_capture(busy)
        with patch.object(netcapture, "DRAIN_SECONDS", 0), self.assertRaisesRegex(SystemExit, "did not drain"):
            capture.stop()
        self.socket.close.assert_called_once()
        capture.thread.join(2)
        self.assertFalse(capture.thread.is_alive())


if __name__ == "__main__":
    unittest.main()

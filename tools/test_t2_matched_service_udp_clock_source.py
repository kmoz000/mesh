"""Source-only admission check; hosted C test proves the runtime branch."""
from pathlib import Path
import unittest


class ClockBranchTest(unittest.TestCase):
    def test_clock_precedes_argument_parsing_and_socket_setup(self):
        source = Path(__file__).with_name("t2-matched-service-udp.c").read_text()
        main = source.split("int main(int argc, char **argv) {", 1)[1]
        clock = main.split("struct settings s = {0};", 1)[0]
        self.assertIn('strcmp(argv[1], "clock") == 0', clock)
        self.assertIn("mono_ns()", clock)
        self.assertIn("fflush(stdout)", clock)
        for forbidden in ("parse_settings(", "init_flow(", "open_flow(",
                          "if_nametoindex(", "socket("):
            self.assertNotIn(forbidden, clock)
        self.assertLess(main.index('strcmp(argv[1], "clock") == 0'),
                        main.index("parse_settings(argc, argv, &s)"))


if __name__ == "__main__":
    unittest.main()

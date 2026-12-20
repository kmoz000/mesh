# Read-only future relay init on an unchanged physical T2

The helper and renderer from 0220b2d5 ran against the live committed controller and its enrolled legacy relay. It matched the protected association on both ends, selected the on-link IPv4 pair, verified the root return route and obtained independent source validation on the relay. The proposed init produced the expected agent command and environment while retaining the installed MLO preference with its single station active.

The staged candidate and init matched the CI archive from ff749594. Filtering, syntax and future config checks took place in private tmpfs. The ordinary relay kept its incumbent process, active interface and configuration. Its test stage was removed. Runtime adoption of the active station still requires an ownership check, and this receipt grants no claim on the station.

// Read-only nl80211 GET_INTERFACE dump for one exact T2 VIF/phy identity.
// Sends only CTRL_CMD_GETFAMILY and NL80211_CMD_GET_INTERFACE.
#define _POSIX_C_SOURCE 200809L
#include <errno.h>
#include <linux/genetlink.h>
#include <linux/netlink.h>
#include <linux/nl80211.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/time.h>
#include <time.h>
#include <unistd.h>

_Static_assert(NL80211_ATTR_WIPHY_TX_POWER_SETTING == 97,
               "unexpected nl80211 setting attribute ABI");
_Static_assert(NL80211_ATTR_WIPHY_TX_POWER_LEVEL == 98,
               "unexpected nl80211 level attribute ABI");

static int parse_u32(const char *text, uint32_t *value) {
    if (!text[0]) return -1;
    for (const unsigned char *digit = (const unsigned char *)text; *digit; digit++)
        if (*digit < '0' || *digit > '9') return -1;
    char *end = NULL;
    errno = 0;
    unsigned long number = strtoul(text, &end, 10);
    if (errno || *end || number > UINT32_MAX) return -1;
    *value = (uint32_t)number;
    return 0;
}

static int request(int fd, uint16_t family, uint8_t command,
                   uint32_t seq, int dump) {
    union {
        struct nlmsghdr align;
        char bytes[NLMSG_SPACE(GENL_HDRLEN) + NLA_ALIGN(NLA_HDRLEN + 8)];
    } packet = {0};
    char *buffer = packet.bytes;
    struct nlmsghdr *nl = (struct nlmsghdr *)buffer;
    nl->nlmsg_len = NLMSG_LENGTH(GENL_HDRLEN);
    nl->nlmsg_type = family;
    nl->nlmsg_flags = NLM_F_REQUEST | (dump ? NLM_F_DUMP : 0);
    nl->nlmsg_seq = seq;
    struct genlmsghdr *genl = (struct genlmsghdr *)NLMSG_DATA(nl);
    genl->cmd = command;
    genl->version = 1;
    if (!dump) {
        size_t offset = NLMSG_ALIGN(nl->nlmsg_len);
        struct nlattr *attr = (struct nlattr *)(buffer + offset);
        attr->nla_type = CTRL_ATTR_FAMILY_NAME;
        attr->nla_len = NLA_HDRLEN + sizeof("nl80211");
        memcpy((char *)attr + NLA_HDRLEN, "nl80211", sizeof("nl80211"));
        nl->nlmsg_len = offset + NLA_ALIGN(attr->nla_len);
    }
    struct sockaddr_nl kernel = {.nl_family = AF_NETLINK};
    return sendto(fd, buffer, nl->nlmsg_len, 0,
                  (struct sockaddr *)&kernel, sizeof(kernel)) ==
           (ssize_t)nl->nlmsg_len ? 0 : -1;
}

struct observed {
    uint32_t ifindex;
    uint32_t phy;
    uint32_t setting;
    int32_t level;
    int ifindex_seen;
    int phy_seen;
    int setting_seen;
    int level_seen;
};

static int read_attrs(const struct nlmsghdr *nl, int control,
                      uint16_t *family, struct observed *out) {
    if (nl->nlmsg_len < NLMSG_LENGTH(GENL_HDRLEN)) return -1;
    size_t left = nl->nlmsg_len - NLMSG_LENGTH(GENL_HDRLEN);
    const char *cursor = (const char *)NLMSG_DATA(nl) + GENL_HDRLEN;
    while (left) {
        if (left < NLA_HDRLEN) return -1;
        const struct nlattr *attr = (const struct nlattr *)cursor;
        if (attr->nla_len < NLA_HDRLEN || attr->nla_len > left) return -1;
        size_t length = attr->nla_len - NLA_HDRLEN;
        const void *data = cursor + NLA_HDRLEN;
        uint16_t type = attr->nla_type & NLA_TYPE_MASK;
        if (control && type == CTRL_ATTR_FAMILY_ID) {
            if (length != sizeof(*family) || *family) return -1;
            memcpy(family, data, sizeof(*family));
        } else if (!control && type == NL80211_ATTR_IFINDEX) {
            if (length != sizeof(out->ifindex) || out->ifindex_seen) return -1;
            memcpy(&out->ifindex, data, sizeof(out->ifindex));
            out->ifindex_seen = 1;
        } else if (!control && type == NL80211_ATTR_WIPHY) {
            if (length != sizeof(out->phy) || out->phy_seen) return -1;
            memcpy(&out->phy, data, sizeof(out->phy));
            out->phy_seen = 1;
        } else if (!control && type == NL80211_ATTR_WIPHY_TX_POWER_SETTING) {
            if (length != sizeof(out->setting) || out->setting_seen) return -1;
            memcpy(&out->setting, data, sizeof(out->setting));
            out->setting_seen = 1;
        } else if (!control && type == NL80211_ATTR_WIPHY_TX_POWER_LEVEL) {
            if (length != sizeof(out->level) || out->level_seen) return -1;
            memcpy(&out->level, data, sizeof(out->level));
            out->level_seen = 1;
        }
        size_t step = NLA_ALIGN(attr->nla_len);
        if (step > left) return -1;
        cursor += step;
        left -= step;
    }
    return 0;
}

static const char *setting_name(uint32_t value) {
    switch (value) {
    case NL80211_TX_POWER_AUTOMATIC: return "automatic";
    case NL80211_TX_POWER_LIMITED: return "limited";
    case NL80211_TX_POWER_FIXED: return "fixed";
    default: return "unknown";
    }
}

int main(int argc, char **argv) {
    uint32_t target_ifindex, target_phy;
    if (argc != 3 || parse_u32(argv[1], &target_ifindex) ||
        parse_u32(argv[2], &target_phy) || !target_ifindex) {
        fprintf(stderr, "usage: t2_nl80211_interface_power_readonly IFINDEX PHY_NUMBER\n");
        return 2;
    }
    int fd = socket(AF_NETLINK, SOCK_RAW, NETLINK_GENERIC);
    if (fd < 0) { perror("socket"); return 1; }
    struct timeval timeout = {.tv_sec = 2};
    if (setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &timeout, sizeof(timeout))) {
        perror("SO_RCVTIMEO"); close(fd); return 1;
    }
    struct sockaddr_nl local = {.nl_family = AF_NETLINK};
    if (bind(fd, (struct sockaddr *)&local, sizeof(local))) {
        perror("bind"); close(fd); return 1;
    }
    uint16_t family = 0;
    uint32_t seq = 1;
    if (request(fd, GENL_ID_CTRL, CTRL_CMD_GETFAMILY, seq, 0)) {
        perror("GETFAMILY"); close(fd); return 1;
    }
    struct observed match = {0};
    int matches = 0;
    struct timespec started;
    if (clock_gettime(CLOCK_MONOTONIC, &started)) {
        perror("clock_gettime"); close(fd); return 1;
    }
    for (int phase = 0; phase < 2; phase++) {
        if (phase) {
            seq = 2;
            if (!family || request(fd, family, NL80211_CMD_GET_INTERFACE, seq, 1)) {
                perror("GET_INTERFACE"); close(fd); return 1;
            }
        }
        int complete = 0;
        for (int rounds = 0; rounds < 128 && !complete; rounds++) {
            struct timespec now;
            if (clock_gettime(CLOCK_MONOTONIC, &now) ||
                now.tv_sec - started.tv_sec > 8) {
                fputs("nl80211 overall deadline exceeded\n", stderr);
                close(fd); return 1;
            }
            union { struct nlmsghdr align; char bytes[65536]; } packet;
            char *buffer = packet.bytes;
            struct sockaddr_nl from = {0};
            struct iovec iov = {.iov_base = buffer, .iov_len = sizeof(packet.bytes)};
            struct msghdr hdr = {.msg_name = &from, .msg_namelen = sizeof(from),
                                 .msg_iov = &iov, .msg_iovlen = 1};
            ssize_t count = recvmsg(fd, &hdr, 0);
            if (count < 0) { perror("recvmsg"); close(fd); return 1; }
            if (!count) { fputs("empty netlink reply\n", stderr); close(fd); return 1; }
            if ((hdr.msg_flags & MSG_TRUNC) || from.nl_pid != 0) {
                fputs("truncated or non-kernel netlink reply\n", stderr);
                close(fd); return 1;
            }
            int remaining = (int)count;
            for (struct nlmsghdr *nl = (struct nlmsghdr *)buffer;
                 NLMSG_OK(nl, remaining); nl = NLMSG_NEXT(nl, remaining)) {
                if (nl->nlmsg_seq != seq) continue;
                if (nl->nlmsg_flags & NLM_F_DUMP_INTR) {
                    fputs("interrupted netlink dump\n", stderr);
                    close(fd); return 1;
                }
                if (nl->nlmsg_type == NLMSG_DONE) {
                    if (!phase) {
                        fputs("unexpected or interrupted dump completion\n", stderr);
                        close(fd); return 1;
                    }
                    complete = 1;
                    continue;
                }
                if (nl->nlmsg_type == NLMSG_ERROR) {
                    if (nl->nlmsg_len < NLMSG_LENGTH(sizeof(struct nlmsgerr))) {
                        fputs("short netlink error\n", stderr); close(fd); return 1;
                    }
                    struct nlmsgerr error;
                    memcpy(&error, NLMSG_DATA(nl), sizeof(error));
                    if (error.error) {
                        fprintf(stderr, "netlink_errno=%d\n", -error.error);
                        close(fd); return 1;
                    }
                    continue;
                }
                if (nl->nlmsg_type != (phase ? family : GENL_ID_CTRL)) continue;
                struct observed item = {0};
                if (read_attrs(nl, !phase, &family, &item)) {
                    fputs("malformed netlink attributes\n", stderr);
                    close(fd); return 1;
                }
                if (!phase) { complete = family != 0; continue; }
                if (!item.ifindex_seen || item.ifindex != target_ifindex) continue;
                if (!item.phy_seen || item.phy != target_phy || ++matches > 1) {
                    fputs("VIF phy mismatch or duplicate identity\n", stderr);
                    close(fd); return 1;
                }
                match = item;
            }
            if (remaining != 0) {
                fputs("malformed netlink message framing\n", stderr);
                close(fd); return 1;
            }
        }
        if (!complete) {
            fputs("nl80211 reply incomplete or timed out\n", stderr);
            close(fd); return 1;
        }
    }
    close(fd);
    if (matches != 1) {
        fputs("exact VIF ifindex absent from complete dump\n", stderr);
        return 1;
    }
    if (printf("ifindex=%u phy=%u setting_attr=%s",
               target_ifindex, target_phy,
               match.setting_seen ? "present" : "absent") < 0 ||
        (match.setting_seen &&
         printf(" setting_raw=%u setting_name=%s",
                match.setting, setting_name(match.setting)) < 0) ||
        printf(" level_attr=%s", match.level_seen ? "present" : "absent") < 0 ||
        (match.level_seen && printf(" level_mbm=%d", match.level) < 0) ||
        putchar('\n') == EOF || fflush(stdout) == EOF) {
        perror("stdout");
        return 1;
    }
    return 0;
}

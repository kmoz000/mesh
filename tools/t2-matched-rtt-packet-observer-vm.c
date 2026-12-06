/* Disposable OpenWrt QEMU only: count outgoing RTT ICMP requests while
 * target publication is absent. No network writes. */
#ifndef T2_RTT_PREOPEN_DISPOSABLE_VM
#error packet observer is VM only
#endif
#define _GNU_SOURCE
#include <arpa/inet.h>
#include <errno.h>
#include <linux/if_ether.h>
#include <linux/if_packet.h>
#include <net/if.h>
#include <poll.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <time.h>
#include <unistd.h>

static int64_t mono_ns(void) {
    struct timespec ts;
    if(clock_gettime(CLOCK_MONOTONIC,&ts)) return -1;
    return (int64_t)ts.tv_sec*1000000000LL+ts.tv_nsec;
}
int main(int argc,char **argv) {
    if(argc!=3||(strcmp(argv[1],"br-lan")&&strcmp(argv[1],"eth0"))) return 2;
    char *end=NULL; errno=0; long seconds=strtol(argv[2],&end,10);
    if(errno||!end||*end||seconds<1||seconds>15) return 2;
    unsigned ifindex=if_nametoindex(argv[1]);
    if(!ifindex||access("/sys/class/net/eth5",F_OK)==0||
       access("/sys/class/net/wmbhsta0",F_OK)==0||
       access("/tmp/wmesh-disposable-vm-authorized",R_OK)) return 2;
    int fd=socket(AF_PACKET,SOCK_RAW|SOCK_NONBLOCK,htons(ETH_P_IP));
    if(fd<0) return 2;
    struct sockaddr_ll bind_addr={.sll_family=AF_PACKET,
                                  .sll_protocol=htons(ETH_P_IP),
                                  .sll_ifindex=(int)ifindex};
    if(bind(fd,(struct sockaddr *)&bind_addr,sizeof(bind_addr))) {
        close(fd); return 2;
    }
    struct in_addr source6,source5;
    if(inet_pton(AF_INET,"10.98.99.1",&source6)!=1||
       inet_pton(AF_INET,"10.99.99.1",&source5)!=1) { close(fd); return 2; }
    int64_t started=mono_ns(),now=started;
    if(started<0) { close(fd); return 2; }
    unsigned count=0,other=0;
    while(now-started<seconds*1000000000LL) {
        struct pollfd p={.fd=fd,.events=POLLIN};
        int ready=poll(&p,1,100);
        if(ready<0&&errno!=EINTR) { close(fd); return 2; }
        if(ready>0&&(p.revents&(POLLERR|POLLHUP|POLLNVAL))) {
            close(fd); return 2;
        }
        if(ready>0&&(p.revents&POLLIN)) for(;;) {
            unsigned char packet[2048]; struct sockaddr_ll src;
            socklen_t src_len=sizeof(src);
            ssize_t n=recvfrom(fd,packet,sizeof(packet),MSG_DONTWAIT,
                               (struct sockaddr *)&src,&src_len);
            if(n<0&&(errno==EAGAIN||errno==EWOULDBLOCK)) break;
            if(n<0||src_len<sizeof(src)) { close(fd); return 2; }
            if(src.sll_pkttype!=PACKET_OUTGOING||n<34||
               packet[12]!=0x08||packet[13]!=0x00) continue;
            unsigned ihl=(packet[14]&0x0fU)*4U;
            if((packet[14]>>4)!=4||ihl<20||n<(ssize_t)(14+ihl+8)||
               packet[23]!=1) continue;
            struct in_addr source;
            memcpy(&source,packet+26,sizeof(source));
            if(source.s_addr!=source6.s_addr&&source.s_addr!=source5.s_addr) continue;
            if(packet[14+ihl]==8) count++; else other++;
        }
        now=mono_ns(); if(now<0) { close(fd); return 2; }
    }
    close(fd);
    if(printf("interface=%s icmp_source_packets=%u other_icmp=%u start_ns=%lld end_ns=%lld\n",
              argv[1],count,other,(long long)started,(long long)now)<0||
       fflush(stdout)) return 2;
    return count?3:0;
}

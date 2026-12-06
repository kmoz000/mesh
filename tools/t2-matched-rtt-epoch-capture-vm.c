/* Disposable OpenWrt QEMU only: timestamp outgoing pinned RTT echoes.
 * This observer is independent of the sender CSV and never sends packets. */
#ifndef T2_RTT_PREOPEN_DISPOSABLE_VM
#error packet observer is VM only
#endif
#define _GNU_SOURCE
#include <arpa/inet.h>
#include <errno.h>
#include <limits.h>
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

#define EPOCHS 600U
#define ICMP_BYTES 72U

static unsigned checksum(const unsigned char *p,size_t n) {
    unsigned sum=0;
    for(size_t i=0;i<n;i+=2) sum+=((unsigned)p[i]<<8)|(i+1<n?p[i+1]:0);
    while(sum>>16) sum=(sum&0xffffU)+(sum>>16);
    return (~sum)&0xffffU;
}
static int nonce32(const char *s,unsigned char out[16]) {
    if(!s||strlen(s)!=32) return -1;
    for(unsigned i=0;i<16;i++) {
        unsigned v=0;
        for(unsigned j=0;j<2;j++) {
            unsigned char c=(unsigned char)s[2*i+j];
            if(c>='0'&&c<='9') v=(v<<4)|(c-'0');
            else if(c>='a'&&c<='f') v=(v<<4)|(c-'a'+10);
            else return -1;
        }
        out[i]=(unsigned char)v;
    }
    return 0;
}

static int64_t mono_ns(void) {
    struct timespec ts;
    if(clock_gettime(CLOCK_MONOTONIC,&ts)) return -1;
    return (int64_t)ts.tv_sec*1000000000LL+ts.tv_nsec;
}
static unsigned long long proc_start(void) {
    char row[8192],*end,*close,*save=NULL,*token;
    FILE *f=fopen("/proc/self/stat","r");
    if(!f) return 0;
    if(!fgets(row,sizeof(row),f)) { fclose(f); return 0; }
    fclose(f);
    errno=0; long pid=strtol(row,&end,10);
    if(errno||pid!=(long)getpid()||*end!=' ') return 0;
    close=strrchr(row,')');
    if(!close||close[1]!=' ') return 0;
    token=strtok_r(close+2," \n",&save);
    for(int field=1;field<20;field++) {
        if(!token) return 0;
        token=strtok_r(NULL," \n",&save);
    }
    if(!token) return 0;
    errno=0; unsigned long long start=strtoull(token,&end,10);
    return errno||*end||!start?0:start;
}
int main(int argc,char **argv) {
    if(access("/sys/class/net/eth5",F_OK)==0||
       access("/sys/class/net/wmbhsta0",F_OK)==0||
       access("/tmp/wmesh-disposable-vm-authorized",R_OK)) return 2;
    if(argc==2&&!strcmp(argv[1],"now")) {
        int64_t now=mono_ns();
        return now<0||printf("mono_ns=%lld\n",(long long)now)<0||fflush(stdout)?2:0;
    }
    if(argc!=5||(strcmp(argv[1],"br-lan")&&strcmp(argv[1],"eth0"))||
       strlen(argv[4])!=1||strchr("ABC",argv[4][0])==NULL) return 2;
    char *end=NULL; errno=0; long seconds=strtol(argv[2],&end,10);
    unsigned char nonce[16];
    if(errno||!end||*end||seconds<1||seconds>50||nonce32(argv[3],nonce)) return 2;
    unsigned ifindex=if_nametoindex(argv[1]);
    if(!ifindex) return 2;
    int fd=socket(AF_PACKET,SOCK_RAW|SOCK_NONBLOCK,htons(ETH_P_ALL));
    if(fd<0) return 2;
    struct sockaddr_ll bind_addr={.sll_family=AF_PACKET,
                                  .sll_protocol=htons(ETH_P_ALL),
                                  .sll_ifindex=(int)ifindex};
    if(bind(fd,(struct sockaddr *)&bind_addr,sizeof(bind_addr))) {
        close(fd); return 2;
    }
    struct in_addr source6,source5,peer6,peer5;
    if(inet_pton(AF_INET,"10.98.99.1",&source6)!=1||
       inet_pton(AF_INET,"10.99.99.1",&source5)!=1||
       inet_pton(AF_INET,"10.98.99.2",&peer6)!=1||
       inet_pton(AF_INET,"10.99.99.2",&peer5)!=1) { close(fd); return 2; }
    int64_t started=mono_ns(),now=started;
    unsigned long long start_ticks=proc_start();
    if(started<0||!start_ticks||
       printf("bound interface=%s ifindex=%u pid=%ld start=%llu mono_ns=%lld\n",
              argv[1],ifindex,(long)getpid(),start_ticks,(long long)started)<0||
       fflush(stdout)) { close(fd); return 2; }
    unsigned count=0,other=0,invalid_echo=0,frames=0,outgoing=0,eth_ipv4=0,
             ipv4=0,icmp=0,pinned_source=0,vlan=0,unsupported_l2=0;
    unsigned char seen[EPOCHS]={0};
    int first_ifindex=0,first_pkttype=-1;
    unsigned first_eth=0;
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
            ssize_t n=recvfrom(fd,packet,sizeof(packet),MSG_DONTWAIT|MSG_TRUNC,
                               (struct sockaddr *)&src,&src_len);
            if(n<0&&(errno==EAGAIN||errno==EWOULDBLOCK)) break;
            if(n<0||n>(ssize_t)sizeof(packet)||src_len<sizeof(src)) {
                close(fd); return 2;
            }
            frames++;
            if(frames==1) {
                first_ifindex=src.sll_ifindex;
                first_pkttype=src.sll_pkttype;
                if(n>=14) first_eth=((unsigned)packet[12]<<8)|packet[13];
            }
            if(src.sll_pkttype!=PACKET_OUTGOING) continue;
            outgoing++;
            if(n<14) continue;
            unsigned ether=((unsigned)packet[12]<<8)|packet[13],offset=14;
            for(int tag=0;tag<2&&(ether==0x8100||ether==0x88a8||ether==0x9100);tag++) {
                if(n<(ssize_t)(offset+4)) { ether=0; break; }
                ether=((unsigned)packet[offset+2]<<8)|packet[offset+3];
                offset+=4; vlan++;
            }
            if(ether==0||ether==0x8100||ether==0x88a8||ether==0x9100) {
                unsupported_l2++; continue;
            }
            if(ether!=ETH_P_IP&&ether!=ETH_P_ARP&&ether!=ETH_P_IPV6) {
                unsupported_l2++; continue;
            }
            if(ether!=ETH_P_IP) continue;
            eth_ipv4++;
            if(n<(ssize_t)(offset+20)) continue;
            unsigned ihl=(packet[offset]&0x0fU)*4U;
            if((packet[offset]>>4)!=4||ihl<20||n<(ssize_t)(offset+ihl+8)) continue;
            ipv4++;
            if(packet[offset+9]!=1) continue;
            icmp++;
            struct in_addr source;
            memcpy(&source,packet+offset+12,sizeof(source));
            if(source.s_addr!=source6.s_addr&&source.s_addr!=source5.s_addr) continue;
            pinned_source++;
            if(packet[offset+ihl]!=8) { other++; continue; }
            unsigned icmp_offset=offset+ihl;
            struct in_addr peer;
            memcpy(&peer,packet+offset+16,sizeof(peer));
            unsigned band=source.s_addr==source6.s_addr?6U:5U;
            unsigned epoch=((unsigned)packet[icmp_offset+6]<<8)|packet[icmp_offset+7];
            unsigned ident=((unsigned)packet[icmp_offset+4]<<8)|packet[icmp_offset+5];
            unsigned expected_band=argv[4][0]=='A'?6U:argv[4][0]=='B'?5U:(epoch&1U?5U:6U);
            unsigned ip_size=((unsigned)packet[offset+2]<<8)|packet[offset+3];
            const unsigned char *echo=packet+icmp_offset;
            int valid=epoch<EPOCHS&&band==expected_band&&
                peer.s_addr==(band==6?peer6.s_addr:peer5.s_addr)&&
                ip_size==ihl+ICMP_BYTES&&n>=(ssize_t)(icmp_offset+ICMP_BYTES)&&
                echo[1]==0&&ident==((unsigned)nonce[0]<<8|nonce[1])&&
                !memcmp(echo+8,"WMIC",4)&&echo[12]==1&&
                echo[13]==(unsigned char)argv[4][0]&&echo[14]==band&&
                !memcmp(echo+16,nonce,16)&&checksum(echo,ICMP_BYTES)==0;
            if(valid) for(unsigned i=32;i<ICMP_BYTES;i++)
                if(echo[i]!=(unsigned char)(nonce[i&15U]^(unsigned char)i^
                                            (unsigned char)epoch)) valid=0;
            if(!valid||seen[epoch]) { invalid_echo++; continue; }
            seen[epoch]=1; count++;
            int64_t stamp=mono_ns();
            if(stamp<0||printf("echo interface=%s mono_ns=%lld epoch=%u band=%u id=%u source=%s destination=%s nonce=%s\n",
                argv[1],(long long)stamp,epoch,band,ident,
                band==6?"10.98.99.1":"10.99.99.1",
                band==6?"10.98.99.2":"10.99.99.2",argv[3])<0||
               fflush(stdout)) { close(fd); return 2; }
        }
        now=mono_ns(); if(now<0) { close(fd); return 2; }
    }
    struct tpacket_stats stats;
    socklen_t stats_len=sizeof(stats);
    if(getsockopt(fd,SOL_PACKET,PACKET_STATISTICS,&stats,&stats_len)||
       stats_len!=sizeof(stats)) { close(fd); return 2; }
    close(fd);
    if(printf("summary interface=%s icmp_source_packets=%u other_icmp=%u invalid_echo=%u frames=%u outgoing=%u eth_ipv4=%u ipv4=%u icmp=%u pinned_source=%u vlan=%u unsupported_l2=%u packet_stats=%u packet_drops=%u first_ifindex=%d first_pkttype=%d first_eth=%u start_ns=%lld end_ns=%lld\n",
              argv[1],count,other,invalid_echo,frames,outgoing,eth_ipv4,ipv4,icmp,
              pinned_source,vlan,unsupported_l2,stats.tp_packets,stats.tp_drops,
              first_ifindex,first_pkttype,first_eth,
              (long long)started,(long long)now)<0||
       fflush(stdout)) return 2;
    return stats.tp_drops||unsupported_l2||invalid_echo?2:(count?0:3);
}

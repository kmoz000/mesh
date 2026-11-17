// SPDX-License-Identifier: GPL-2.0
/*
 * wmesh_genl.c — WantasticMesh genetlink control family
 *
 * Registers the "WMESH" generic netlink family with four commands:
 *   GET_TOPO    (1) — dump: return current neighbors (placeholder)
 *   FRAME_RX    (2) — multicast: 0x88B5 frame arrived
 *   FRAME_TX    (3) — doit: inject a 0x88B5 frame
 *   IFACE_EVENT (4) — multicast: interface up/down
 *
 * The module also registers:
 *   - A protocol handler for EtherType 0x88B5 (dev_add_pack) that
 *     multicasts received frames to subscribed userspace clients.
 *   - A netdevice notifier that multicasts interface state changes.
 *
 * Target: Linux 5.4+ (IPQ9574 / QSDK). Builds on 5.4, 5.15, and 6.1
 * via version guards.
 *
 * Copyright (C) 2026 WantasticMesh Authors
 */

#include <linux/module.h>
#include <linux/kernel.h>
#include <linux/init.h>
#include <net/genetlink.h>
#include <linux/netdevice.h>
#include <linux/if_ether.h>
#include <linux/skbuff.h>
#include <linux/version.h>

MODULE_LICENSE("GPL");
MODULE_AUTHOR("WantasticMesh");
MODULE_DESCRIPTION("WantasticMesh genetlink control family");
MODULE_VERSION("0.1.0");

#define WMESH_ETHERTYPE 0x88B5
#define WMESH_MAX_FRAME 1500

/* --- Command IDs --- */
enum {
	WMESH_CMD_UNSPEC,
	WMESH_CMD_GET_TOPO    = 1,
	WMESH_CMD_FRAME_RX    = 2,
	WMESH_CMD_FRAME_TX    = 3,
	WMESH_CMD_IFACE_EVENT = 4,
	__WMESH_CMD_MAX,
};

/* --- Attribute IDs --- */
enum {
	WMESH_ATTR_UNSPEC,
	WMESH_ATTR_IFINDEX    = 1,
	WMESH_ATTR_MAC        = 2,
	WMESH_ATTR_FRAME      = 3,
	WMESH_ATTR_FRAME_LEN  = 4,
	WMESH_ATTR_EVENT_TYPE = 5,
	__WMESH_ATTR_MAX,
};
#define WMESH_ATTR_MAX (__WMESH_ATTR_MAX - 1)

/* --- Interface event types --- */
enum {
	WMESH_EV_IF_UP         = 1,
	WMESH_EV_IF_DOWN       = 2,
	WMESH_EV_IF_REGISTER   = 3,
	WMESH_EV_IF_UNREGISTER = 4,
};

/* --- Attribute policy (family-level since 5.2) --- */
static const struct nla_policy wmesh_policy[WMESH_ATTR_MAX + 1] = {
	[WMESH_ATTR_IFINDEX]    = { .type = NLA_U32 },
	[WMESH_ATTR_MAC]        = { .len  = ETH_ALEN },
	[WMESH_ATTR_FRAME]      = { .type = NLA_BINARY, .len = WMESH_MAX_FRAME },
	[WMESH_ATTR_FRAME_LEN]  = { .type = NLA_U16 },
	[WMESH_ATTR_EVENT_TYPE] = { .type = NLA_U8 },
};

/* Multicast group for async events (FRAME_RX, IFACE_EVENT) */
static const struct genl_multicast_group wmesh_mcgrps[] = {
	{ .name = "events" },
};

/* Forward declaration */
static struct genl_family wmesh_family;

/*
 * wmesh_cmd_get_topo — dump handler (placeholder)
 *
 * A full implementation would walk the kernel's neighbor state and emit
 * one message per neighbor. For now, return an empty dump.
 */
static int wmesh_cmd_get_topo_dumpit(struct sk_buff *skb,
				     struct netlink_callback *cb)
{
	return 0;
}

/*
 * wmesh_cmd_frame_tx — inject a 0x88B5 frame on a network interface.
 *
 * Required attributes: IFINDEX, MAC (destination), FRAME, FRAME_LEN.
 * The frame payload is wrapped in an Ethernet header with EtherType 0x88B5
 * and transmitted via dev_queue_xmit.
 */
static int wmesh_cmd_frame_tx(struct sk_buff *skb, struct genl_info *info)
{
	struct net_device *dev;
	struct sk_buff *txskb;
	u32 ifindex;
	void *frame_data;
	u16 frame_len;
	int ret;

	if (!info->attrs[WMESH_ATTR_IFINDEX] ||
	    !info->attrs[WMESH_ATTR_MAC] ||
	    !info->attrs[WMESH_ATTR_FRAME] ||
	    !info->attrs[WMESH_ATTR_FRAME_LEN])
		return -EINVAL;

	ifindex = nla_get_u32(info->attrs[WMESH_ATTR_IFINDEX]);
	frame_data = nla_data(info->attrs[WMESH_ATTR_FRAME]);
	frame_len = nla_get_u16(info->attrs[WMESH_ATTR_FRAME_LEN]);

	if (frame_len > WMESH_MAX_FRAME ||
	    frame_len != nla_len(info->attrs[WMESH_ATTR_FRAME]))
		return -EINVAL;

	dev = dev_get_by_index(genl_info_net(info), ifindex);
	if (!dev)
		return -ENODEV;

	if (!(dev->flags & IFF_UP)) {
		dev_put(dev);
		return -ENETDOWN;
	}

	txskb = alloc_skb(LL_RESERVED_SPACE(dev) + frame_len, GFP_KERNEL);
	if (!txskb) {
		dev_put(dev);
		return -ENOMEM;
	}

	skb_reserve(txskb, LL_RESERVED_SPACE(dev));
	skb_put_data(txskb, frame_data, frame_len);
	txskb->dev = dev;
	txskb->protocol = htons(WMESH_ETHERTYPE);

	ret = dev_hard_header(txskb, dev, WMESH_ETHERTYPE,
			      nla_data(info->attrs[WMESH_ATTR_MAC]),
			      dev->dev_addr, frame_len);
	if (ret < 0) {
		kfree_skb(txskb);
		dev_put(dev);
		return ret;
	}

	ret = dev_queue_xmit(txskb);
	dev_put(dev);

	/* NET_XMIT_CN means queued but congested — still success from the
	 * sender's perspective. net_xmit_errno maps SUCCESS/CN to 0 and
	 * DROP to -ENOBUFS. */
	return net_xmit_errno(ret);
}

/* --- genl operations --- */
static const struct genl_ops wmesh_ops[] = {
	{
		.cmd    = WMESH_CMD_GET_TOPO,
		.dumpit = wmesh_cmd_get_topo_dumpit,
	},
	{
		.cmd    = WMESH_CMD_FRAME_TX,
		.doit   = wmesh_cmd_frame_tx,
		.flags  = GENL_ADMIN_PERM,
	},
};

/* --- Family registration ---
 *
 * ABI timeline:
 *   5.2+  .policy is family-level (moved from per-op)
 *   6.1+  .resv_start_op required (validation of future command numbers)
 *
 * We use .ops/.n_ops (not .small_ops) so the module builds on 5.4 without
 * ifdefs for the ops struct.
 */
static struct genl_family wmesh_family = {
	.name       = "WMESH",
	.version    = 1,
	.maxattr    = WMESH_ATTR_MAX,
	.policy     = wmesh_policy,
#if LINUX_VERSION_CODE >= KERNEL_VERSION(6, 1, 0)
	.resv_start_op = __WMESH_CMD_MAX,
#endif
	.module     = THIS_MODULE,
	.ops        = wmesh_ops,
	.n_ops      = ARRAY_SIZE(wmesh_ops),
	.mcgrps     = wmesh_mcgrps,
	.n_mcgrps   = ARRAY_SIZE(wmesh_mcgrps),
};

/*
 * wmesh_multicast_frame_rx — send a FRAME_RX event to subscribers.
 *
 * Called from the protocol handler in softirq context.
 */
static void wmesh_multicast_frame_rx(struct net_device *dev,
				     const unsigned char *src_mac,
				     const void *data, u16 len)
{
	struct sk_buff *msg;
	void *hdr;

	if (!genl_has_listeners(&wmesh_family, dev_net(dev), 0))
		return;

	msg = nlmsg_new(NLMSG_DEFAULT_SIZE, GFP_ATOMIC);
	if (!msg)
		return;

	hdr = genlmsg_put(msg, 0, 0, &wmesh_family, 0, WMESH_CMD_FRAME_RX);
	if (!hdr)
		goto free;

	if (nla_put_u32(msg, WMESH_ATTR_IFINDEX, dev->ifindex) ||
	    nla_put(msg, WMESH_ATTR_MAC, ETH_ALEN, src_mac) ||
	    nla_put(msg, WMESH_ATTR_FRAME, len, data) ||
	    nla_put_u16(msg, WMESH_ATTR_FRAME_LEN, len))
		goto cancel;

	genlmsg_end(msg, hdr);
	genlmsg_multicast(&wmesh_family, msg, 0, 0, GFP_ATOMIC);
	return;

cancel:
	genlmsg_cancel(msg, hdr);
free:
	nlmsg_free(msg);
}

/*
 * wmesh_rcv — EtherType 0x88B5 protocol handler.
 *
 * Registered via dev_add_pack. Runs in softirq context. Multicasts
 * received frames to the "events" group.
 */
static int wmesh_rcv(struct sk_buff *skb, struct net_device *dev,
		     struct packet_type *pt, struct net_device *orig_dev)
{
	const unsigned char *src;

	/* Multiple ptypes may be registered for 0x88B5 (e.g. AF_PACKET in
	 * wmeshd's transport layer). deliver_skb increments skb->users, so
	 * we must clone before touching data. */
	skb = skb_share_check(skb, GFP_ATOMIC);
	if (!skb)
		return NET_RX_DROP;

	if (skb->len > WMESH_MAX_FRAME)
		goto drop;

	if (!pskb_may_pull(skb, skb->len))
		goto drop;

	src = eth_hdr(skb)->h_source;
	wmesh_multicast_frame_rx(dev, src, skb->data, skb->len);

drop:
	kfree_skb(skb);
	return NET_RX_SUCCESS;
}

static struct packet_type wmesh_ptype = {
	.type = cpu_to_be16(WMESH_ETHERTYPE),
	.func = wmesh_rcv,
};

/*
 * wmesh_multicast_iface_event — send an IFACE_EVENT to subscribers.
 */
static void wmesh_multicast_iface_event(struct net_device *dev, u8 ev_type)
{
	struct sk_buff *msg;
	void *hdr;

	if (!genl_has_listeners(&wmesh_family, dev_net(dev), 0))
		return;

	msg = nlmsg_new(NLMSG_DEFAULT_SIZE, GFP_KERNEL);
	if (!msg)
		return;

	hdr = genlmsg_put(msg, 0, 0, &wmesh_family, 0, WMESH_CMD_IFACE_EVENT);
	if (!hdr)
		goto free;

	if (nla_put_u32(msg, WMESH_ATTR_IFINDEX, dev->ifindex) ||
	    nla_put(msg, WMESH_ATTR_MAC, ETH_ALEN, dev->dev_addr) ||
	    nla_put_u8(msg, WMESH_ATTR_EVENT_TYPE, ev_type))
		goto cancel;

	genlmsg_end(msg, hdr);
	genlmsg_multicast(&wmesh_family, msg, 0, 0, GFP_KERNEL);
	return;

cancel:
	genlmsg_cancel(msg, hdr);
free:
	nlmsg_free(msg);
}

/*
 * wmesh_netdev_event — netdevice notifier callback.
 *
 * Multicasts interface state changes to the "events" group so wmeshd
 * can track interface lifecycle without polling.
 */
static int wmesh_netdev_event(struct notifier_block *nb,
			      unsigned long event, void *ptr)
{
	struct net_device *dev = netdev_notifier_info_to_dev(ptr);

	switch (event) {
	case NETDEV_UP:
		wmesh_multicast_iface_event(dev, WMESH_EV_IF_UP);
		break;
	case NETDEV_DOWN:
		wmesh_multicast_iface_event(dev, WMESH_EV_IF_DOWN);
		break;
	case NETDEV_REGISTER:
		wmesh_multicast_iface_event(dev, WMESH_EV_IF_REGISTER);
		break;
	case NETDEV_UNREGISTER:
		wmesh_multicast_iface_event(dev, WMESH_EV_IF_UNREGISTER);
		break;
	}

	return NOTIFY_OK;
}

static struct notifier_block wmesh_netdev_nb = {
	.notifier_call = wmesh_netdev_event,
};

/* --- Module init / exit --- */

static int __init wmesh_genl_init(void)
{
	int ret;

	ret = genl_register_family(&wmesh_family);
	if (ret) {
		pr_err("wmesh_genl: failed to register family: %d\n", ret);
		return ret;
	}

	ret = register_netdevice_notifier(&wmesh_netdev_nb);
	if (ret) {
		pr_err("wmesh_genl: failed to register notifier: %d\n", ret);
		genl_unregister_family(&wmesh_family);
		return ret;
	}

	dev_add_pack(&wmesh_ptype);

	pr_info("wmesh_genl: family registered, EtherType 0x%04x handler active\n",
		WMESH_ETHERTYPE);
	return 0;
}

static void __exit wmesh_genl_exit(void)
{
	dev_remove_pack(&wmesh_ptype);
	unregister_netdevice_notifier(&wmesh_netdev_nb);
	genl_unregister_family(&wmesh_family);
	pr_info("wmesh_genl: unregistered\n");
}

module_init(wmesh_genl_init);
module_exit(wmesh_genl_exit);

// SPDX-License-Identifier: GPL-2.0
/*
 * wmesh_ethertype — fast-path protocol handler for EtherType 0x88B5
 *
 * Registers a packet type handler via dev_add_pack and exposes a /dev/wmesh
 * character device (miscdevice) for userspace frame capture and injection.
 * Bypasses the socket layer for lower-latency frame delivery than AF_PACKET.
 *
 * RX: Softirq protocol handler enqueues frames into a ring buffer. Userspace
 *     reads one frame at a time, each prefixed with a 12-byte header:
 *       bytes 0-3:   ifindex   (uint32 LE)
 *       bytes 4-9:   source MAC (6 bytes)
 *       bytes 10-11: payload length (uint16 LE)
 *       bytes 12+:   payload
 *
 * TX: Userspace writes the same header format. The module builds an Ethernet
 *     frame and transmits via dev_queue_xmit.
 *
 * Copyright (c) 2026 WantasticMesh contributors
 */

#include <linux/module.h>
#include <linux/kernel.h>
#include <linux/init.h>
#include <linux/fs.h>
#include <linux/slab.h>
#include <linux/vmalloc.h>
#include <linux/mm.h>
#include <linux/netdevice.h>
#include <linux/if_ether.h>
#include <linux/if_arp.h>
#include <linux/miscdevice.h>
#include <linux/poll.h>
#include <linux/uaccess.h>
#include <linux/version.h>
#include <linux/log2.h>

#if LINUX_VERSION_CODE < KERNEL_VERSION(5, 4, 0)
#error "wmesh_ethertype requires kernel 5.4 or later"
#endif

#define WMESH_ETHERTYPE    0x88B5
#define WMESH_HDR_LEN      12

MODULE_LICENSE("GPL v2");
MODULE_AUTHOR("WantasticMesh");
MODULE_DESCRIPTION("Fast-path EtherType 0x88B5 protocol handler");

static unsigned int ring_size = 256;
module_param(ring_size, uint, 0444);
MODULE_PARM_DESC(ring_size, "RX ring slot count (power of 2, default 256)");

static unsigned int max_frame = 1500;
module_param(max_frame, uint, 0444);
MODULE_PARM_DESC(max_frame, "Maximum frame payload size in bytes (default 1500)");

/*
 * Ring slot: 12-byte header followed by payload. The struct uses a flexible
 * array member; actual allocation is WMESH_HDR_LEN + max_frame per slot.
 */
struct wmesh_frame {
	__le32 ifindex;
	u8     src[ETH_ALEN];
	__le16 len;
	u8     data[];
};

static struct {
	u8               *buf;        /* kvmalloc'd ring storage */
	size_t            slot_size;  /* WMESH_HDR_LEN + max_frame */
	unsigned int      mask;       /* ring_size - 1 */
	unsigned int      head;       /* producer (softirq) */
	unsigned int      tail;       /* consumer (process) */
	spinlock_t        lock;
	wait_queue_head_t wq;
} wmesh_rx;

static inline struct wmesh_frame *ring_slot(unsigned int idx)
{
	return (struct wmesh_frame *)(wmesh_rx.buf + idx * wmesh_rx.slot_size);
}

static inline unsigned int ring_count(void)
{
	return (wmesh_rx.head - wmesh_rx.tail) & wmesh_rx.mask;
}

/* Protocol handler — runs in softirq (BH) context. */
static int wmesh_rcv(struct sk_buff *skb, struct net_device *dev,
		     struct packet_type *pt, struct net_device *orig_dev)
{
	struct wmesh_frame *f;
	unsigned int head, next;

	if (skb->len > max_frame)
		goto drop;

	spin_lock(&wmesh_rx.lock);

	head = wmesh_rx.head;
	next = (head + 1) & wmesh_rx.mask;

	/* Ring full — drop oldest to make room. */
	if (next == wmesh_rx.tail)
		wmesh_rx.tail = (wmesh_rx.tail + 1) & wmesh_rx.mask;

	f = ring_slot(head);
	f->ifindex = cpu_to_le32(dev->ifindex);
	memcpy(f->src, eth_hdr(skb)->h_source, ETH_ALEN);
	f->len = cpu_to_le16(skb->len);
	skb_copy_bits(skb, 0, f->data, skb->len);

	wmesh_rx.head = next;

	spin_unlock(&wmesh_rx.lock);

	wake_up_interruptible(&wmesh_rx.wq);

drop:
	kfree_skb(skb);
	return NET_RX_SUCCESS;
}

static struct packet_type wmesh_ptype = {
	.type = cpu_to_be16(WMESH_ETHERTYPE),
	.func = wmesh_rcv,
};

/*
 * Per-open bounce buffer. copy_to_user/copy_from_user can fault/sleep and
 * must not be called under spinlock. Each open allocates a bounce buffer
 * sized for one maximum frame.
 */
struct wmesh_priv {
	u8 *bounce;
};

static int wmesh_cdev_open(struct inode *inode, struct file *fp)
{
	struct wmesh_priv *priv;

	priv = kmalloc(sizeof(*priv), GFP_KERNEL);
	if (!priv)
		return -ENOMEM;

	priv->bounce = kmalloc(WMESH_HDR_LEN + max_frame, GFP_KERNEL);
	if (!priv->bounce) {
		kfree(priv);
		return -ENOMEM;
	}

	fp->private_data = priv;
	return nonseekable_open(inode, fp);
}

static int wmesh_cdev_release(struct inode *inode, struct file *fp)
{
	struct wmesh_priv *priv = fp->private_data;

	if (priv) {
		kfree(priv->bounce);
		kfree(priv);
	}
	return 0;
}

static ssize_t wmesh_cdev_read(struct file *fp, char __user *ubuf,
			       size_t count, loff_t *off)
{
	struct wmesh_priv *priv = fp->private_data;
	struct wmesh_frame *f;
	size_t frame_len;

	if (wmesh_rx.head == wmesh_rx.tail) {
		if (fp->f_flags & O_NONBLOCK)
			return -EAGAIN;
		if (wait_event_interruptible(wmesh_rx.wq,
				wmesh_rx.head != wmesh_rx.tail))
			return -ERESTARTSYS;
	}

	spin_lock_bh(&wmesh_rx.lock);

	if (wmesh_rx.head == wmesh_rx.tail) {
		spin_unlock_bh(&wmesh_rx.lock);
		return -EAGAIN;
	}

	f = ring_slot(wmesh_rx.tail);
	frame_len = WMESH_HDR_LEN + le16_to_cpu(f->len);

	if (count < frame_len) {
		spin_unlock_bh(&wmesh_rx.lock);
		return -EMSGSIZE;
	}

	memcpy(priv->bounce, f, frame_len);
	wmesh_rx.tail = (wmesh_rx.tail + 1) & wmesh_rx.mask;

	spin_unlock_bh(&wmesh_rx.lock);

	if (copy_to_user(ubuf, priv->bounce, frame_len))
		return -EFAULT;

	return frame_len;
}

static ssize_t wmesh_cdev_write(struct file *fp, const char __user *ubuf,
				size_t count, loff_t *off)
{
	struct wmesh_priv *priv = fp->private_data;
	struct wmesh_frame *hdr;
	struct net_device *dev;
	struct sk_buff *skb;
	u16 payload_len;
	u32 ifindex;
	int ret;

	if (count < WMESH_HDR_LEN)
		return -EINVAL;
	if (count > WMESH_HDR_LEN + max_frame)
		return -EMSGSIZE;

	if (copy_from_user(priv->bounce, ubuf, count))
		return -EFAULT;

	hdr = (struct wmesh_frame *)priv->bounce;
	ifindex = le32_to_cpu(hdr->ifindex);
	payload_len = le16_to_cpu(hdr->len);

	if (payload_len > max_frame)
		return -EMSGSIZE;
	if (count < WMESH_HDR_LEN + payload_len)
		return -EINVAL;

	dev = dev_get_by_index(&init_net, ifindex);
	if (!dev)
		return -ENODEV;

	if (dev->type != ARPHRD_ETHER) {
		dev_put(dev);
		return -ENXIO;
	}

	skb = alloc_skb(LL_RESERVED_SPACE(dev) + payload_len +
			dev->needed_tailroom, GFP_KERNEL);
	if (!skb) {
		dev_put(dev);
		return -ENOMEM;
	}

	skb_reserve(skb, LL_RESERVED_SPACE(dev));
	skb_put_data(skb, priv->bounce + WMESH_HDR_LEN, payload_len);

	skb->dev = dev;
	skb->protocol = htons(WMESH_ETHERTYPE);

	ret = dev_hard_header(skb, dev, WMESH_ETHERTYPE,
			      hdr->src, dev->dev_addr, payload_len);
	if (ret < 0) {
		kfree_skb(skb);
		dev_put(dev);
		return ret;
	}

	/* dev_queue_xmit consumes the skb on all paths. */
	ret = dev_queue_xmit(skb);
	dev_put(dev);

	/* Negative = real errno (e.g. -ENETDOWN); preserve it. */
	if (ret < 0)
		return ret;
	if (ret != NET_XMIT_SUCCESS && ret != NET_XMIT_CN)
		return net_xmit_errno(ret);

	return count;
}

static __poll_t wmesh_cdev_poll(struct file *fp,
				struct poll_table_struct *wait)
{
	__poll_t mask = EPOLLOUT | EPOLLWRNORM;

	poll_wait(fp, &wmesh_rx.wq, wait);

	if (wmesh_rx.head != wmesh_rx.tail)
		mask |= EPOLLIN | EPOLLRDNORM;

	return mask;
}

static const struct file_operations wmesh_cdev_fops = {
	.owner   = THIS_MODULE,
	.open    = wmesh_cdev_open,
	.release = wmesh_cdev_release,
	.read    = wmesh_cdev_read,
	.write   = wmesh_cdev_write,
	.poll    = wmesh_cdev_poll,
};

static struct miscdevice wmesh_cdev = {
	.minor = MISC_DYNAMIC_MINOR,
	.name  = "wmesh",
	.fops  = &wmesh_cdev_fops,
	.mode  = 0600,
};

static int __init wmesh_init(void)
{
	int ret;

	if (!is_power_of_2(ring_size) || ring_size < 2) {
		pr_err("wmesh: ring_size must be a power of 2 >= 2 (got %u)\n",
		       ring_size);
		return -EINVAL;
	}
	if (max_frame < 1 || max_frame > 0xFFFF) {
		pr_err("wmesh: max_frame must be 1..65535 (got %u)\n",
		       max_frame);
		return -EINVAL;
	}

	wmesh_rx.slot_size = WMESH_HDR_LEN + max_frame;
	wmesh_rx.mask = ring_size - 1;
	wmesh_rx.head = 0;
	wmesh_rx.tail = 0;
	spin_lock_init(&wmesh_rx.lock);
	init_waitqueue_head(&wmesh_rx.wq);

	wmesh_rx.buf = kvmalloc_array(ring_size, wmesh_rx.slot_size,
				      GFP_KERNEL | __GFP_ZERO);
	if (!wmesh_rx.buf)
		return -ENOMEM;

	ret = misc_register(&wmesh_cdev);
	if (ret) {
		kvfree(wmesh_rx.buf);
		return ret;
	}

	dev_add_pack(&wmesh_ptype);
	pr_info("wmesh: EtherType 0x%04x handler registered (ring=%u max_frame=%u)\n",
		WMESH_ETHERTYPE, ring_size, max_frame);
	return 0;
}

static void __exit wmesh_exit(void)
{
	dev_remove_pack(&wmesh_ptype);
	misc_deregister(&wmesh_cdev);
	kvfree(wmesh_rx.buf);
	pr_info("wmesh: unregistered\n");
}

module_init(wmesh_init);
module_exit(wmesh_exit);

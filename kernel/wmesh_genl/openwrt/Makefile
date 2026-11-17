# package/kernel/wmesh-genl/Makefile
#
# OpenWrt / QSDK package for the WantasticMesh genetlink kernel module.
# Build: make package/wmesh-genl/compile V=s
# Install: opkg install kmod-wmesh-genl_*.ipk
#
# Layout assumption: this openwrt/ directory is used in-tree alongside
# wmesh_genl.c and Kbuild in the parent directory. Build/Prepare copies
# sources from ../. If the directory is relocated, update the paths.

include $(TOPDIR)/rules.mk

PKG_NAME:=wmesh-genl
PKG_VERSION:=0.1.0
PKG_RELEASE:=1
PKG_LICENSE:=GPL-2.0

include $(INCLUDE_DIR)/kernel.mk
include $(INCLUDE_DIR)/package.mk

define KernelPackage/wmesh-genl
  SUBMENU:=Network Support
  TITLE:=WantasticMesh genetlink control family
  FILES:=$(PKG_BUILD_DIR)/wmesh_genl.ko
  AUTOLOAD:=$(call AutoLoad,91,wmesh_genl)
endef

define KernelPackage/wmesh-genl/description
  Registers the WMESH generic netlink family for fast topology events,
  EtherType 0x88B5 frame delivery, and kernel-initiated interface
  notifications. Used by the wmeshd control-plane daemon.
endef

define Build/Prepare
	$(CP) ../wmesh_genl.c $(PKG_BUILD_DIR)/
	$(CP) ../Kbuild $(PKG_BUILD_DIR)/Makefile
endef

define Build/Compile
	$(MAKE) -C "$(LINUX_DIR)" \
		$(KERNEL_MAKE_FLAGS) \
		M="$(PKG_BUILD_DIR)" \
		modules
endef

$(eval $(call KernelPackage,wmesh-genl))

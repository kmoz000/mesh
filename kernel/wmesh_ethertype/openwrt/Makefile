include $(TOPDIR)/rules.mk

PKG_NAME:=wmesh-ethertype
PKG_VERSION:=0.1.0
PKG_RELEASE:=1
PKG_LICENSE:=GPL-2.0

include $(INCLUDE_DIR)/kernel.mk
include $(INCLUDE_DIR)/package.mk

define KernelPackage/wmesh-ethertype
  SUBMENU:=Network Support
  TITLE:=WantasticMesh EtherType 0x88B5 fast path
  FILES:=$(PKG_BUILD_DIR)/wmesh_ethertype.ko
  AUTOLOAD:=$(call AutoLoad,89,wmesh_ethertype)
endef

define KernelPackage/wmesh-ethertype/description
  Kernel protocol handler for WantasticMesh control frames (EtherType 0x88B5).
  Provides /dev/wmesh for low-latency frame injection and capture.
endef

define Build/Prepare
	mkdir -p $(PKG_BUILD_DIR)
	$(CP) $(CURDIR)/../wmesh_ethertype.c $(CURDIR)/../Kbuild $(PKG_BUILD_DIR)/
endef

define Build/Compile
	$(MAKE) -C "$(LINUX_DIR)" \
		$(KERNEL_MAKE_FLAGS) \
		M="$(PKG_BUILD_DIR)" \
		modules
endef

$(eval $(call KernelPackage,wmesh-ethertype))

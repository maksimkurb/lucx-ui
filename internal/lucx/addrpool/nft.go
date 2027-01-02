package addrpool

// NftClearFlowLabel rewrites the first IPv6 word: version 6, no traffic class, no flow label. Kernel 7.0
// refuses `ip6 flowlabel set 0`; a masked write makes `nft list` allocate 1 GB.
const NftClearFlowLabel = "@nh,0,32 set 0x60000000"

package addrpool

// NftClearFlowLabel zeroes the IPv6 flow label and keeps the traffic class. Do not replace it with
// `ip6 flowlabel set 0`: nft compiles that to a 3-byte write at header offset 1, kernel 7.0 refuses
// the write and silently drops out of the rule before its address rewrite.
const NftClearFlowLabel = "@nh,0,32 set @nh,0,32 & 0xfff00000"

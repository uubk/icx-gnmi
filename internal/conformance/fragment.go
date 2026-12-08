package conformance

// labFragment holds values for the nodes of the grammar, for the instances
// the checks make: documentation addresses, VLANs from 3001, names that
// start with "conftest". Its ports stand for nothing; the checks take ports
// from -test-ports only. A value of the starting configuration is never
// taken where it would change what the switch has.
const labFragment = `ver 08.0.30-conformance
!
lag conftest static id 201
 ports ethernet 0/1/1 to 0/1/2
 primary-port 0/1/1
 lacp-timeout long
 deploy
!
vlan 3001 name conftest by port
 tagged ethe 0/1/1
 untagged ethe 0/1/2
 router-interface ve 3001
 spanning-tree
 spanning-tree rstp
 spanning-tree priority 4096
 spanning-tree 802-1w priority 8192
 spanning-tree 802-1w ethe 0/1/1 path-cost 20000 priority 64 admin-edge-port
 multicast version 3
 webauth
  auth-mode username-password auth-methods local
!
authentication
 auth-default-vlan 3002
 restricted-vlan 3003
 critical-vlan 3004
 auth-fail-action restricted-vlan
 auth-order mac-auth dot1x
 auth-vlan-mode multiple-untagged
 re-authentication
 reauth-period 3000
 max-hw-age 80
 max-sw-age 130
 disable-aging
 disable-aging permitted-mac-only
 disable-aging denied-mac-only
 dot1x enable
 dot1x enable ethe 0/1/1
 dot1x max-req 3
 dot1x max-reauth-req 3
 dot1x timeout quiet-period 30
 dot1x timeout supplicant 20
 dot1x timeout tx-period 20
 mac-authentication enable
 mac-authentication enable ethe 0/1/1
 mac-authentication dot1x-override
 mac-authentication password-format xx-xx-xx-xx-xx-xx upper-case
!
system-max ip-route-default-vrf 2500
system-max ip6-route-default-vrf 900
system-max ip-route-vrf 1000
!
vrf conftest
 rd 64999:301
 ip router-id 198.51.100.77
 address-family ipv4 max-route 64
 ip route 203.0.113.192/27 198.51.100.78 7
 exit-address-family
 address-family ipv6 max-route 32
 exit-address-family
exit-vrf
!
aaa authentication web-server default local
aaa authentication enable implicit-user
aaa authentication login privilege-mode
aaa authorization exec default local
aaa accounting exec default start-stop radius
access-list 51 permit host 198.51.100.51
access-list 51 deny host 198.51.100.52
clock summer-time
clock timezone gmt GMT+01
console timeout 10
enable aaa console
enable super-user-password conftest-pw
enable port-config-password conftest-pw
enable read-only-password conftest-pw
errdisable recovery interval 150
hostname conftest-sw
ip dhcp-client disable
ip dhcp-server enable
ip dhcp-server pool conftest
 lease 0 4 0
 network 198.51.100.192 255.255.255.192
 dhcp-default-router 198.51.100.193
 dns-server 198.51.100.53
 domain-name conftest.example
 netbios-name-server 198.51.100.54
 excluded-address 198.51.100.193 198.51.100.200
 next-bootstrap-server 198.51.100.55
 bootfile conftest.bin
 deploy
!
ip dns domain-list conftest.example
ip dns server-address 198.51.100.53
ip multicast active
ip multicast leave-wait-time 3
ip multicast query-interval 60
ip multicast version 3
ip multicast age-interval 140
ip route 203.0.113.224/28 198.51.100.254 9
ip router-id 198.51.100.76
ip ssh idle-time 30
ip ssh timeout 60
ip access-list extended conftest-ext
 permit ip any any
 deny ip host 198.51.100.52 any
!
ipv6 unicast-routing
ipv6 raguard policy conftest
 logging
 maximum-preference medium
 prefix-list conftest
!
ipv6 raguard vlan 3001 policy conftest
ipv6 access-list conftest-v6
 permit ipv6 any any
 deny ipv6 host 2001:db8:c0f::1 any
!
logging buffered 100
logging console
logging facility local6
logging host 198.51.100.50 udp-port 5514
loop-detection-interval 20
mac-age 500
management-vrf conftest
radius-server host 198.51.100.40 auth-port 1645 acct-port 1646 default key conftest-key dot1x
radius-server key conftest-key
radius-server retransmit 4
radius-server timeout 5
snmp-server contact conformance test
snmp-server location lab rack 1
snmp-server enable vlan 3001
snmp-server host 198.51.100.163 version v3 priv conftest
snmp-server group conftest v3 priv access 51 read all write none notify none
snmp-server user conftest conftest v3 access 5 encrypted auth sha 0f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c priv encrypted des 00112233445566778899aabbccddeeff
snmp-server trap-source loopback 4
snmp-server view conftest 1.3.6.1.2.1 included
snmp-server view conftest2 1.3.6.1.2.2 excluded
snmp-server enable traps holddown-time 30
tacacs-server host 198.51.100.49 auth-port 4949 default key conftest-key
tacacs-server key conftest-key
no telnet server
username conftest password conftest-pw
no web-management http
banner exec $conftest-exec$
banner incoming $conftest-incoming$
banner motd $conftest-motd$
web-management https
!
ntp
 server 198.51.100.123 version 3 minpoll 5 maxpoll 9
 peer 198.51.100.124 version 3 minpoll 5 maxpoll 9
 master stratum 3
!
hitless-failover enable
!
router ospf
 area 0
 area 31 stub 5 no-summary
 area 32 nssa 5
 area 33
 area 31 range 203.0.113.0 255.255.255.192 advertise cost 10
 area 33 virtual-link 198.51.100.250
 default-information-originate always metric 20 metric-type type1
 redistribute static route-map conftest
 auto-cost reference-bandwidth 10000
 default-metric 20
 distance external 120
 distance inter-area 115
 distance intra-area 105
 metric-type type1
 default-passive-interface
!
ipv6 router ospf
 area 0
 default-information-originate always metric 20 metric-type type1
 redistribute connected route-map conftest
!
interface ethernet 0/1/3
 port-name conformance test port
 disable
 speed-duplex 100-full
 ip address 203.0.113.161 255.255.255.252
 ip ospf area 0
 ip ospf authentication-key conftest-key
 ip ospf cost 10
 ip ospf dead-interval 30
 ip ospf hello-interval 5
 ip ospf network point-to-point
 ip ospf passive
 ip ospf priority 0
 ip access-group conftest-ext in
 bandwidth 2000
 ipv6 address 2001:db8:c0f:3::1/64
 ipv6 enable
 ipv6 ospf area 0
 ipv6 ospf cost 10
 ipv6 ospf passive
 ipv6 traffic-filter conftest-v6 in
 authentication auth-default-vlan 3002
 authentication max-sessions 32
 authentication auth-order dot1x mac-auth
 authentication fail-action restricted-vlan 3003
 authentication reauth-timeout 60
 dot1x port-control auto
 dot1x auth-filter 1 3001
 mac-authentication apply-mac-auth-filter 2
 use-radius-server 198.51.100.40
 loop-detection
 dual-mode 3001
 voice-vlan 3005
 inline power
 dhcp snooping trust
 stp-protect
 broadcast limit 8192
 unknown-unicast limit
 raguard trust
 optical-monitor 3
 port security
  enable
  maximum 4
  age 10 absolute
  violation restrict 10
  secure-mac-address 0000.5e00.5301 3001
!
interface ve 3001
 port-name conformance test ve
 vrf forwarding conftest
 ip address 203.0.113.129 255.255.255.224
 ip ospf area 0
 ip ospf authentication-key conftest-key
 ip ospf cost 10
 ip ospf dead-interval 30
 ip ospf hello-interval 5
 ip ospf network point-to-point
 ip ospf passive
 ip ospf priority 0
 ip access-group conftest-ext in
 bandwidth 2000
 ipv6 address 2001:db8:c0f:1::1/64
 ipv6 enable
 ipv6 ospf area 0
 ipv6 ospf cost 10
 ipv6 ospf passive
 ipv6 traffic-filter conftest-v6 in
!
interface loopback 4
 vrf forwarding conftest
 ip address 203.0.113.250 255.255.255.255
 ip ospf area 0
 ip ospf authentication-key conftest-key
 ip ospf cost 10
 ip ospf dead-interval 30
 ip ospf hello-interval 5
 ip ospf network point-to-point
 ip ospf passive
 ip ospf priority 0
 ipv6 address 2001:db8:c0f:4::1/128
 ipv6 ospf area 0
 ipv6 ospf cost 10
 ipv6 ospf passive
!
interface tunnel 4
 port-name conformance tunnel
 vrf forwarding conftest
 tunnel mode gre ip
 tunnel source loopback 4
 tunnel destination 203.0.113.2
 keepalive 12 4
 ip address 203.0.113.177 255.255.255.252
 ip mtu 1400
 ip ospf area 0
 ip ospf authentication-key conftest-key
 ip ospf cost 10
 ip ospf dead-interval 30
 ip ospf hello-interval 5
 ip ospf network point-to-point
 ip ospf passive
 ip ospf priority 0
 ip access-group conftest-ext in
 ipv6 address 2001:db8:c0f:5::1/64
 ipv6 ospf area 0
 ipv6 ospf cost 10
 ipv6 ospf passive
!
router bgp
 local-as 64999
 address-family ipv4 unicast
 local-as 64998
 neighbor 203.0.113.98 remote-as 64997
 no neighbor 203.0.113.97 activate
 redistribute connected
 exit-address-family
 address-family ipv4 unicast vrf conftest
 local-as 64996
 neighbor 203.0.113.99 remote-as 64997
 no neighbor 203.0.113.96 activate
 redistribute static
 exit-address-family
 address-family ipv6 unicast vrf conftest
 neighbor 2001:db8:c0f:6::99 remote-as 64997
 redistribute connected
 exit-address-family
!
lldp run
!
end
`

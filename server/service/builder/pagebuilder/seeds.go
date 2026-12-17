package pagebuilder

// Embedded homepage seeds, mirroring v11 ThemePreset::readHomepageSeed:
// presets/{id}/homepage.json with presets/default-homepage.json as the
// fallback. These are read-only data from the reference kit; the
// sanitizer always deep-copies them before returning.

const (
	seedDefaultHomepage = `{
  "template": "index/index",
  "layout": "base",
  "page_type": "home",
  "layout_mod": "home",
  "regions": {
    "site_header": [],
    "hero": [
      {
        "component": "header_decor",
        "props": {
          "width": "100%",
          "height": 72,
          "image": ""
        }
      }
    ],
    "channel": [
      {
        "component": "channel_strip",
        "props": {
          "compact": false,
          "chip_limit": 11,
          "show_icons": true,
          "show_more": true,
          "type_ids": [],
          "show_live": false,
          "show_gbook": true,
          "show_map": true
        }
      },
      {
        "component": "theme_ads",
        "props": {
          "slot": "icon1"
        }
      }
    ],
    "content": [
      {
        "component": "filmstrip_layout",
        "slots": {
          "banner": [
            {
              "component": "vod_carousel",
              "props": {
                "num": 6,
                "by": "hits_month",
                "type": 0,
                "fill_by": "hits_month"
              }
            }
          ],
          "feed": [
            {
              "component": "vod_list",
              "props": {
                "num": 12,
                "by": "hits_day",
                "order": "desc",
                "type": 0,
                "render": "filmstrip"
              }
            }
          ]
        },
        "props": {
          "type": 0
        }
      },
      {
        "component": "section",
        "props": {
          "variant": "plain",
          "title": "热门推荐",
          "icon": "fire",
          "more_url": "vod/index",
          "title_key": "string_sec_hot"
        },
        "slots": {
          "body": [
            {
              "component": "vod_list",
              "props": {
                "num": 12,
                "by": "hits_month",
                "order": "desc",
                "type": 0,
                "render": "slider",
                "scroll_rows": 2,
                "scroll_arrows": false
              }
            }
          ]
        }
      },
      {
        "component": "theme_ads",
        "props": {
          "slot": "all"
        }
      },
      {
        "component": "columns",
        "props": {
          "cols": [
            8,
            4
          ],
          "stack_at": 720
        },
        "slots": {
          "0": [
            {
              "component": "section",
              "props": {
                "variant": "plain",
                "title": "最新更新",
                "more_url": "vod/index",
                "title_key": "string_sec_latest"
              },
              "slots": {
                "body": [
                  {
                    "component": "vod_list",
                    "props": {
                      "num": 12,
                      "by": "time",
                      "order": "desc",
                      "type": 0,
                      "render": "grid"
                    }
                  }
                ]
              }
            }
          ],
          "1": [
            {
              "component": "section",
              "props": {
                "variant": "card",
                "title": "本周排行",
                "icon": "bar-chart",
                "title_key": "string_sec_rank"
              },
              "slots": {
                "body": [
                  {
                    "component": "rank_list",
                    "props": {
                      "period": "week",
                      "num": 5,
                      "type": 0,
                      "fill": true,
                      "fill_num": 12
                    }
                  }
                ]
              }
            }
          ]
        }
      },
      {
        "component": "section",
        "props": {
          "variant": "plain",
          "title": "专题推荐",
          "icon": "collection",
          "more_url": "topic/index",
          "title_key": "string_sec_topic"
        },
        "slots": {
          "body": [
            {
              "component": "topic_list",
              "props": {
                "num": 8,
                "by": "hits",
                "order": "desc"
              }
            }
          ]
        }
      },
      {
        "component": "section",
        "props": {
          "variant": "plain",
          "title": "热门漫画",
          "icon": "book",
          "more_url": "manga/index",
          "title_key": "string_sec_manga"
        },
        "slots": {
          "body": [
            {
              "component": "manga_list",
              "props": {
                "num": 10,
                "by": "time",
                "order": "desc",
                "type": 0,
                "render": "grid",
                "card": "poster-v",
                "ratio": "3-4"
              }
            }
          ]
        }
      },
      {
        "component": "novel_home_zone",
        "props": {
          "type_num": 2,
          "row_num": 10,
          "by": "time"
        }
      }
    ],
    "sidebar": [],
    "footer": [
      {
        "component": "site_footer",
        "props": {
          "variant": "default",
          "copyright": "",
          "show_nav": true,
          "show_friends": true,
          "logo": ""
        }
      },
      {
        "component": "bottom_nav",
        "props": {}
      }
    ]
  }
}
`

	seedCleanHomepage = `{
    "template": "index/index",
    "layout": "base",
    "page_type": "home",
    "layout_mod": "home",
    "regions": {
        "site_header": [],
        "hero": [
            {
                "component": "header_decor",
                "props": {
                    "width": "100%",
                    "height": 72,
                    "image": ""
                }
            }
        ],
        "channel": [
            {
                "component": "channel_strip",
                "props": {
                    "compact": false,
                    "chip_limit": 11,
                    "show_icons": true,
                    "show_more": true,
                    "type_ids": [],
                    "show_live": false,
                    "show_gbook": true,
                    "show_map": true
                }
            },
            {
                "component": "theme_ads",
                "props": {
                    "slot": "icon1"
                }
            }
        ],
        "content": [
            {
                "component": "filmstrip_layout",
                "slots": {
                    "banner": [
                        {
                            "component": "vod_carousel",
                            "props": {
                                "num": 6,
                                "by": "hits_month",
                                "type": 0,
                                "fill_by": "hits_month"
                            }
                        }
                    ],
                    "feed": [
                        {
                            "component": "vod_list",
                            "props": {
                                "num": 12,
                                "by": "hits_day",
                                "order": "desc",
                                "type": 0,
                                "render": "filmstrip"
                            }
                        }
                    ]
                },
                "props": {
                    "type": 0
                }
            },
            {
                "component": "section",
                "props": {
                    "variant": "plain",
                    "title": "热门推荐",
                    "icon": "fire",
                    "more_url": "vod/index",
                    "title_key": "string_sec_hot"
                },
                "slots": {
                    "body": [
                        {
                            "component": "vod_list",
                            "props": {
                                "num": 12,
                                "by": "hits_month",
                                "order": "desc",
                                "type": 0,
                                "render": "slider",
                                "scroll_rows": 2,
                                "scroll_arrows": false
                            }
                        }
                    ]
                }
            },
            {
                "component": "theme_ads",
                "props": {
                    "slot": "all"
                }
            },
            {
                "component": "columns",
                "props": {
                    "cols": [
                        8,
                        4
                    ],
                    "stack_at": 720
                },
                "slots": [
                    [
                        {
                            "component": "section",
                            "props": {
                                "variant": "plain",
                                "title": "最新更新",
                                "more_url": "vod/index",
                                "title_key": "string_sec_latest"
                            },
                            "slots": {
                                "body": [
                                    {
                                        "component": "vod_list",
                                        "props": {
                                            "num": 12,
                                            "by": "time",
                                            "order": "desc",
                                            "type": 0,
                                            "render": "grid",
                                            "card": "poster-h",
                                            "ratio": "16-9"
                                        }
                                    }
                                ]
                            }
                        }
                    ],
                    [
                        {
                            "component": "section",
                            "props": {
                                "variant": "card",
                                "title": "本周排行",
                                "icon": "bar-chart",
                                "title_key": "string_sec_rank"
                            },
                            "slots": {
                                "body": [
                                    {
                                        "component": "rank_list",
                                        "props": {
                                            "period": "week",
                                            "num": 5,
                                            "type": 0,
                                            "fill": true,
                                            "fill_num": 12
                                        }
                                    }
                                ]
                            }
                        }
                    ]
                ]
            },
            {
                "component": "section",
                "props": {
                    "variant": "plain",
                    "title": "专题推荐",
                    "icon": "collection",
                    "more_url": "topic/index",
                    "title_key": "string_sec_topic"
                },
                "slots": {
                    "body": [
                        {
                            "component": "topic_list",
                            "props": {
                                "num": 8,
                                "by": "hits",
                                "order": "desc"
                            }
                        }
                    ]
                }
            },
            {
                "component": "section",
                "props": {
                    "variant": "plain",
                    "title": "热门漫画",
                    "icon": "book",
                    "more_url": "manga/index",
                    "title_key": "string_sec_manga"
                },
                "slots": {
                    "body": [
                        {
                            "component": "manga_list",
                            "props": {
                                "num": 10,
                                "by": "time",
                                "order": "desc",
                                "type": 0,
                                "render": "grid",
                                "card": "poster-v",
                                "ratio": "3-4"
                            }
                        }
                    ]
                }
            },
            {
                "component": "novel_home_zone",
                "props": {
                    "type_num": 2,
                    "row_num": 10,
                    "by": "time"
                }
            }
        ],
        "sidebar": [],
        "footer": [
            {
                "component": "site_footer",
                "props": {
                    "variant": "default",
                    "copyright": "",
                    "show_nav": true,
                    "show_friends": true,
                    "logo": ""
                }
            },
            {
                "component": "bottom_nav",
                "props": []
            }
        ]
    }
}
`

	seedNp2Homepage = `{
    "template": "index/index",
    "layout": "base",
    "layout_mod": "home",
    "page_type": "home",
    "regions": {
        "site_header": [
            {
                "component": "app_top_chrome",
                "props": {
                    "tab": "home",
                    "embed_search": false
                }
            }
        ],
        "hero": [],
        "channel": [],
        "content": [
            {
                "component": "theme_ads",
                "props": {
                    "slot": "icon1"
                }
            },
            {
                "component": "ads_grid",
                "props": {
                    "variant": "splash",
                    "items": [
                        {
                            "id": "ad_1",
                            "label": "电影",
                            "href": "",
                            "cover": ""
                        },
                        {
                            "id": "ad_2",
                            "label": "连续剧",
                            "href": "",
                            "cover": ""
                        },
                        {
                            "id": "ad_3",
                            "label": "综艺",
                            "href": "",
                            "cover": ""
                        },
                        {
                            "id": "ad_4",
                            "label": "动漫",
                            "href": "",
                            "cover": ""
                        },
                        {
                            "id": "ad_5",
                            "label": "短剧",
                            "href": "",
                            "cover": ""
                        },
                        {
                            "id": "ad_6",
                            "label": "纪录片",
                            "href": "",
                            "cover": ""
                        },
                        {
                            "id": "ad_7",
                            "label": "排行",
                            "href": "",
                            "cover": ""
                        },
                        {
                            "id": "ad_8",
                            "label": "专题",
                            "href": "",
                            "cover": ""
                        },
                        {
                            "id": "ad_9",
                            "label": "更新",
                            "href": "",
                            "cover": ""
                        },
                        {
                            "id": "ad_10",
                            "label": "搜索",
                            "href": "",
                            "cover": ""
                        }
                    ]
                }
            },
            {
                "component": "vod_list_np2",
                "props": {
                    "title": "热门推荐",
                    "title_mode": "custom",
                    "icon": "fire",
                    "layout": "grid2",
                    "num": 12,
                    "by": "hits_month",
                    "order": "desc",
                    "type_pick": "all",
                    "type": 0,
                    "top_types_index": 1,
                    "show_shuffle": true,
                    "show_more": true
                }
            },
            {
                "component": "theme_ads",
                "props": {
                    "slot": "all"
                }
            },
            {
                "component": "vod_list_np2",
                "props": {
                    "title": "最新更新",
                    "title_mode": "custom",
                    "icon": "spark",
                    "layout": "hscroll",
                    "num": 12,
                    "by": "time",
                    "order": "desc",
                    "type_pick": "all",
                    "type": 0,
                    "top_types_index": 1,
                    "show_shuffle": false,
                    "show_more": true
                }
            },
            {
                "component": "vod_list_np2",
                "props": {
                    "title": "高分佳作",
                    "title_mode": "custom",
                    "icon": "star",
                    "layout": "cols3",
                    "num": 12,
                    "by": "score",
                    "order": "desc",
                    "type_pick": "all",
                    "type": 0,
                    "top_types_index": 1,
                    "show_shuffle": false,
                    "show_more": true
                }
            }
        ],
        "sidebar": [],
        "footer": []
    },
    "layout_compile": {
        "chrome_fallbacks": false,
        "site_header": true,
        "hero": true,
        "channel": false,
        "footer": false
    },
    "twig_sets": {
        "np2_tab": "home"
    },
    "extra_page_class": "np2-home-page"
}
`

	seedSidebarHomepage = `{
    "template": "index/index",
    "layout": "base",
    "page_title": "",
    "chrome_opts": {
        "header_decor": false,
        "channel_strip": false
    },
    "chrome": [
        {
            "component": "site_nav",
            "props": {
                "max": 12,
                "show_search": true,
                "type_ids": []
            }
        }
    ],
    "blocks": [
        {
            "component": "theme_ads",
            "props": {
                "slot": "icon1"
            }
        },
        {
            "component": "carousel-fullbleed",
            "props": {
                "num": 8,
                "by": "hits",
                "type": 0
            }
        },
        {
            "component": "section",
            "props": {
                "variant": "plain",
                "title": "重磅推荐",
                "icon": "fire",
                "more_url": "vod/index",
                "title_key": "string_sec_featured"
            },
            "slots": {
                "body": [
                    {
                        "component": "vod_list",
                        "props": {
                            "num": 12,
                            "by": "hits_month",
                            "order": "desc",
                            "type": 0,
                            "render": "grid"
                        }
                    }
                ]
            }
        },
        {
            "component": "theme_ads",
            "props": {
                "slot": "all"
            }
        },
        {
            "component": "section",
            "props": {
                "variant": "plain",
                "title": "最新更新",
                "more_url": "vod/index",
                "title_key": "string_sec_latest"
            },
            "slots": {
                "body": [
                    {
                        "component": "vod_list",
                        "props": {
                            "num": 12,
                            "by": "time",
                            "order": "desc",
                            "type": 0,
                            "render": "slider"
                        }
                    }
                ]
            }
        },
        {
            "component": "section",
            "props": {
                "variant": "plain",
                "title": "专题推荐",
                "icon": "collection",
                "more_url": "topic/index",
                "title_key": "string_sec_topic"
            },
            "slots": {
                "body": [
                    {
                        "component": "topic_list",
                        "props": {
                            "num": 8,
                            "by": "hits",
                            "order": "desc"
                        }
                    }
                ]
            }
        }
    ]
}
`
)

// homepageSeedFor returns the embedded homepage seed for a normalized
// preset id, falling back to default-homepage.json when the preset has no
// own seed.
func homepageSeedFor(id string) string {
	switch id {
	case "preset-clean":
		return seedCleanHomepage
	case "preset-np2":
		return seedNp2Homepage
	case "preset-sidebar":
		return seedSidebarHomepage
	default:
		return seedDefaultHomepage
	}
}
